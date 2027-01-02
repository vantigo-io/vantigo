package products

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/vantigo-io/vantigo/server/internal/apicommon"
	"github.com/vantigo-io/vantigo/server/internal/contracts"
	"github.com/vantigo-io/vantigo/server/internal/products/gen"
	"github.com/vantigo-io/vantigo/server/internal/products/store"
)

// This file is whom a price list is for (pricing and units design PU4, PU16,
// PU35): the groups and customers of a selected list, each a set replaced
// whole. Products keeps their ids and asks the customer directory for the
// names, and for whether an id it is given exists. Customers is optional: with
// it turned off a list still reads, with ids for names, and changing the sets
// is 503 dependency_unavailable.

// maxPriceListCustomers is how many customers one list names. More than that is
// what a customer group is for.
const maxPriceListCustomers = 1000

// customersView is the customers module's key for seeing customers and their
// groups. Which of them have an agreed price is customer data, so naming them,
// in an answer or a request, needs it beside the price lists' own keys (PU32);
// the customers module's own list of groups needs it too. It is
// checked here and not in the contract's x-vantigo-access: the router refuses
// a rule naming a permission that is not in the composed catalog, and the
// catalog has it only while the customers module is on.
const customersView = "customers:view"

// maySeeCustomers reports whether the caller may be told which customers and
// groups a list is for. With the customers module off nobody holds its key, and only
// ids are left to tell: the price list key alone opens those.
func (s *server) maySeeCustomers(ctx context.Context) bool {
	return s.deps.Directory == nil || s.hasPermission(ctx, customersView)
}

// priceListGroups is the list's groups by name, a deleted one — or every one,
// with the customers module off — without a name, last; nil for a caller who may
// not see them.
func (s *server) priceListGroups(ctx context.Context, q *store.Queries, listID int32) (*[]gen.PriceListGroup, error) {
	if !s.maySeeCustomers(ctx) {
		return nil, nil
	}
	ids, err := q.PriceListGroupIDs(ctx, listID)
	if err != nil {
		return nil, fmt.Errorf("products: price list groups: %w", err)
	}
	names := map[uuid.UUID]string{}
	if s.deps.Directory != nil && len(ids) > 0 {
		entries, err := s.deps.Directory.Groups(ctx, ids)
		if err != nil {
			return nil, fmt.Errorf("products: name price list groups: %w", err)
		}
		for _, e := range entries {
			names[e.ID] = e.Name
		}
	}
	out := make([]gen.PriceListGroup, 0, len(ids))
	for _, id := range ids {
		g := gen.PriceListGroup{Id: id}
		if name, ok := names[id]; ok {
			g.Name = &name
		}
		out = append(out, g)
	}
	slices.SortStableFunc(out, func(a, b gen.PriceListGroup) int { return compareNames(a.Name, b.Name) })
	return &out, nil
}

// priceListCustomers is the list's customers by name, nil for a caller who may
// not see them.
func (s *server) priceListCustomers(ctx context.Context, q *store.Queries, listID int32) (*[]gen.PriceListCustomer, error) {
	if !s.maySeeCustomers(ctx) {
		return nil, nil
	}
	ids, err := q.PriceListCustomerIDs(ctx, listID)
	if err != nil {
		return nil, fmt.Errorf("products: price list customers: %w", err)
	}
	known := map[int32]contracts.CustomerEntry{}
	if s.deps.Directory != nil && len(ids) > 0 {
		entries, err := s.deps.Directory.Customers(ctx, ids)
		if err != nil {
			return nil, fmt.Errorf("products: name price list customers: %w", err)
		}
		for _, e := range entries {
			known[e.ID] = e
		}
	}
	out := make([]gen.PriceListCustomer, 0, len(ids))
	for _, id := range ids {
		c := gen.PriceListCustomer{Id: id}
		if e, ok := known[id]; ok {
			c.Name, c.Archived = &e.Name, e.Archived
		}
		out = append(out, c)
	}
	slices.SortStableFunc(out, func(a, b gen.PriceListCustomer) int { return compareNames(a.Name, b.Name) })
	return &out, nil
}

// compareNames orders names ignoring case, one missing last.
func compareNames(a, b *string) int {
	switch {
	case a == nil && b == nil:
		return 0
	case a == nil:
		return 1
	case b == nil:
		return -1
	}
	return cmp.Compare(strings.ToLower(*a), strings.ToLower(*b))
}

// selectedPriceList reads the list for a replacement of one of its sets and
// refuses what needs no lock: a list for everyone has no sets, and a revision
// that has moved on is not worth asking the directory about. The write checks
// the revision again under the list's lock, so the set read here for the ids it
// already has is the set that is replaced.
func (s *server) selectedPriceList(ctx context.Context, q *store.Queries, id, expectedRevision int32) (*priceListRefusal, error) {
	list, err := q.GetPriceList(ctx, id)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return errPriceListNotFound, nil
	case err != nil:
		return nil, fmt.Errorf("products: get price list: %w", err)
	case list.Revision != expectedRevision:
		return revisionConflict(), nil
	case list.Audience != audienceSelected:
		return priceListConflict(codePriceListForEveryone, "Price list is for everyone",
			"Whom a price list is for is chosen when it is created, and this one is for everyone."), nil
	}
	return nil, nil
}

// PutProductsPriceListsByIdGroups Replace the customer groups a price list is for
// (PUT /api/v1/products/price-lists/{id}/groups)
//
// Naming a group needs customers:view beside the price list keys. A group added
// must exist; one the list already has may stay though it was deleted since
// (PU35).
func (s *server) PutProductsPriceListsByIdGroups(ctx context.Context, req gen.PutProductsPriceListsByIdGroupsRequestObject) (gen.PutProductsPriceListsByIdGroupsResponseObject, error) {
	if req.Body.GroupIds == nil {
		// Left out is not an empty set: it would take everyone off the list.
		return gen.PutProductsPriceListsByIdGroups400ApplicationProblemPlusJSONResponse(apicommon.ValidationProblem(invalidPriceListTitle,
			map[string][]string{"groupIds": {"'groupIds' is required."}})), nil
	}
	out, refused, err := s.replaceGroups(ctx, req.Id, req.Body.ExpectedRevision, uniqueIDs(req.Body.GroupIds))
	switch {
	case err != nil:
		return nil, err
	case refused == nil:
		return gen.PutProductsPriceListsByIdGroups200JSONResponse(out), nil
	case refused.forbidden:
		return gen.PutProductsPriceListsByIdGroups403JSONResponse(apicommon.ForbiddenBody()), nil
	case refused.notFound:
		return gen.PutProductsPriceListsByIdGroups404Response{}, nil
	case refused.errs != nil:
		return gen.PutProductsPriceListsByIdGroups400ApplicationProblemPlusJSONResponse(apicommon.ValidationProblem(invalidPriceListTitle, refused.errs)), nil
	case *refused.problem.Code == codeDependencyUnavailable:
		return gen.PutProductsPriceListsByIdGroups503ApplicationProblemPlusJSONResponse(*refused.problem), nil
	}
	return gen.PutProductsPriceListsByIdGroups409ApplicationProblemPlusJSONResponse(*refused.problem), nil
}

func (s *server) replaceGroups(ctx context.Context, id, expectedRevision int32, groupIDs []uuid.UUID) (gen.PriceListResponse, *priceListRefusal, error) {
	var none gen.PriceListResponse
	if !s.maySeeCustomers(ctx) {
		return none, &priceListRefusal{forbidden: true}, nil
	}
	q := store.New(s.deps.Pool)
	if refused, err := s.selectedPriceList(ctx, q, id, expectedRevision); refused != nil || err != nil {
		return none, refused, err
	}
	if s.deps.Directory == nil {
		return none, customersUnavailable(), nil
	}
	current, err := q.PriceListGroupIDs(ctx, id)
	if err != nil {
		return none, nil, fmt.Errorf("products: price list groups: %w", err)
	}
	added := addedIDs(groupIDs, current)
	entries, err := s.deps.Directory.Groups(ctx, added)
	if err != nil {
		return none, nil, fmt.Errorf("products: look up groups: %w", err)
	}
	for _, groupID := range added {
		if !slices.ContainsFunc(entries, func(e contracts.CustomerGroupEntry) bool { return e.ID == groupID }) {
			return none, invalidPriceList("groupIds", fmt.Sprintf("Customer group %s does not exist.", groupID)), nil
		}
	}
	return s.writePriceList(ctx, id, &expectedRevision, func(txq *store.Queries, list store.ProductsPriceList, w priceListWriter) (store.ProductsPriceList, error) {
		if err := txq.DeletePriceListGroups(ctx, id); err != nil {
			return list, fmt.Errorf("products: clear price list groups: %w", err)
		}
		if err := txq.InsertPriceListGroups(ctx, store.InsertPriceListGroupsParams{PriceListID: id, GroupIds: groupIDs}); err != nil {
			return list, fmt.Errorf("products: set price list groups: %w", err)
		}
		return touchPriceList(ctx, txq, list, w)
	})
}

// PutProductsPriceListsByIdCustomers Replace the customers a price list is for
// (PUT /api/v1/products/price-lists/{id}/customers)
//
// Naming a customer needs customers:view beside the price list keys. A
// customer added must exist and be neither archived — an anonymised person is
// — nor merged away; one the list already has may stay whatever it has become. A
// merge that commits after the directory was asked is found under the lock the
// merge takes (customer_holder.go).
func (s *server) PutProductsPriceListsByIdCustomers(ctx context.Context, req gen.PutProductsPriceListsByIdCustomersRequestObject) (gen.PutProductsPriceListsByIdCustomersResponseObject, error) {
	if req.Body.CustomerIds == nil {
		// Left out is not an empty set: it would take everyone off the list.
		return gen.PutProductsPriceListsByIdCustomers400ApplicationProblemPlusJSONResponse(apicommon.ValidationProblem(invalidPriceListTitle,
			map[string][]string{"customerIds": {"'customerIds' is required."}})), nil
	}
	out, refused, err := s.replaceCustomers(ctx, req.Id, req.Body.ExpectedRevision, uniqueIDs(req.Body.CustomerIds))
	switch {
	case err != nil:
		return nil, err
	case refused == nil:
		return gen.PutProductsPriceListsByIdCustomers200JSONResponse(out), nil
	case refused.forbidden:
		return gen.PutProductsPriceListsByIdCustomers403JSONResponse(apicommon.ForbiddenBody()), nil
	case refused.notFound:
		return gen.PutProductsPriceListsByIdCustomers404Response{}, nil
	case refused.errs != nil:
		return gen.PutProductsPriceListsByIdCustomers400ApplicationProblemPlusJSONResponse(apicommon.ValidationProblem(invalidPriceListTitle, refused.errs)), nil
	case *refused.problem.Code == codeDependencyUnavailable:
		return gen.PutProductsPriceListsByIdCustomers503ApplicationProblemPlusJSONResponse(*refused.problem), nil
	}
	return gen.PutProductsPriceListsByIdCustomers409ApplicationProblemPlusJSONResponse(*refused.problem), nil
}

func (s *server) replaceCustomers(ctx context.Context, id, expectedRevision int32, customerIDs []int32) (gen.PriceListResponse, *priceListRefusal, error) {
	var none gen.PriceListResponse
	if !s.maySeeCustomers(ctx) {
		return none, &priceListRefusal{forbidden: true}, nil
	}
	if len(customerIDs) > maxPriceListCustomers {
		return none, invalidPriceList("customerIds", fmt.Sprintf("A price list names at most %d customers, but %d were given. Use a customer group for more.", maxPriceListCustomers, len(customerIDs))), nil
	}
	q := store.New(s.deps.Pool)
	if refused, err := s.selectedPriceList(ctx, q, id, expectedRevision); refused != nil || err != nil {
		return none, refused, err
	}
	if s.deps.Directory == nil {
		return none, customersUnavailable(), nil
	}
	current, err := q.PriceListCustomerIDs(ctx, id)
	if err != nil {
		return none, nil, fmt.Errorf("products: price list customers: %w", err)
	}
	added := addedIDs(customerIDs, current)
	entries, err := s.deps.Directory.Customers(ctx, added)
	if err != nil {
		return none, nil, fmt.Errorf("products: look up customers: %w", err)
	}
	byID := make(map[int32]contracts.CustomerEntry, len(entries))
	for _, e := range entries {
		byID[e.ID] = e
	}
	for _, customerID := range added {
		e, ok := byID[customerID]
		switch {
		case !ok:
			return none, invalidPriceList("customerIds", fmt.Sprintf("Customer %d does not exist.", customerID)), nil
		case e.MergedInto != nil:
			return none, mergedCustomer(customerID, *e.MergedInto), nil
		case e.Archived:
			return none, invalidPriceList("customerIds", fmt.Sprintf("Customer %d is archived.", customerID)), nil
		}
	}
	lockOutMerges := func(txq *store.Queries) error {
		if err := txq.LockPriceListCustomersShared(ctx); err != nil {
			return fmt.Errorf("products: lock price lists' customers: %w", err)
		}
		merged, err := txq.MergedCustomers(ctx, added)
		if err != nil {
			return fmt.Errorf("products: read merged customers: %w", err)
		}
		if len(merged) > 0 {
			return mergedCustomer(merged[0].CustomerID, merged[0].MergedInto)
		}
		return nil
	}
	return s.writePriceListAfter(ctx, id, &expectedRevision, lockOutMerges, func(txq *store.Queries, list store.ProductsPriceList, w priceListWriter) (store.ProductsPriceList, error) {
		if err := txq.DeletePriceListCustomers(ctx, id); err != nil {
			return list, fmt.Errorf("products: clear price list customers: %w", err)
		}
		if err := txq.InsertPriceListCustomers(ctx, store.InsertPriceListCustomersParams{PriceListID: id, CustomerIds: customerIDs}); err != nil {
			return list, fmt.Errorf("products: set price list customers: %w", err)
		}
		return touchPriceList(ctx, txq, list, w)
	})
}

func mergedCustomer(id, into int32) *priceListRefusal {
	return invalidPriceList("customerIds", fmt.Sprintf("Customer %d was merged into customer %d.", id, into))
}

func touchPriceList(ctx context.Context, txq *store.Queries, list store.ProductsPriceList, w priceListWriter) (store.ProductsPriceList, error) {
	touched, err := txq.TouchPriceList(ctx, store.TouchPriceListParams{ID: list.ID, Now: w.now, By: w.by})
	if err != nil {
		return list, fmt.Errorf("products: advance price list: %w", err)
	}
	return touched, nil
}

// uniqueIDs is ids without repeats, never nil.
func uniqueIDs[T comparable](ids []T) []T {
	return addedIDs(ids, nil)
}

// addedIDs is the ids not among current, without repeats, never nil.
func addedIDs[T comparable](ids, current []T) []T {
	out := []T{}
	seen := make(map[T]bool, len(ids)+len(current))
	for _, id := range current {
		seen[id] = true
	}
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}
