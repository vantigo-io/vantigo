package products

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/vantigo-io/vantigo/server/internal/apicommon"
	"github.com/vantigo-io/vantigo/server/internal/contracts"
	"github.com/vantigo-io/vantigo/server/internal/db"
	"github.com/vantigo-io/vantigo/server/internal/products/gen"
	"github.com/vantigo-io/vantigo/server/internal/products/store"
)

// This file is the price lists themselves (pricing and units design PU2-PU4):
// list, create, get, update, archive, restore and delete. Whom a list is for
// is price_list_audience.go, its rows price_list_rows.go.
//
// Every write but a create is one transaction that first takes the list's row
// FOR UPDATE, so a list, its audience and its rows change one writer at a time
// (PU7). A create counts the lists under an advisory lock of its own.

const (
	priceListNameMaxLength = 100
	maxPriceLists          = 500
	maxPriceListRows       = 20000

	audienceEveryone = "everyone"
	audienceSelected = "selected"

	invalidPriceListTitle = "Invalid price list"

	// priceListNameIndex is the unique index on a list's name among the lists
	// not archived.
	priceListNameIndex = "ux_price_lists_name"
)

// The codes of a price list's refusals (gen.PriceListProblem).
const (
	codeRevisionConflict      = "revision_conflict"
	codePriceListNameTaken    = "price_list_name_taken"
	codePriceListHasRows      = "price_list_has_rows"
	codePriceListForEveryone  = "price_list_for_everyone"
	codePriceOverlap          = "price_overlap"
	codeTooManyPriceLists     = "too_many_price_lists"
	codeTooManyPriceListRows  = "too_many_price_list_rows"
	codeDependencyUnavailable = "dependency_unavailable"
)

// priceListRefusal is what a price list write answers instead of writing: no
// such list or row, field errors, a missing permission, or a coded problem. It
// is an error so that returning it rolls the transaction back.
type priceListRefusal struct {
	notFound  bool
	forbidden bool
	errs      map[string][]string
	problem   *gen.PriceListProblem
}

func (r *priceListRefusal) Error() string { return "products: price list write refused" }

var errPriceListNotFound = &priceListRefusal{notFound: true}

func priceListConflict(code, title, detail string) *priceListRefusal {
	return priceListProblem(http.StatusConflict, code, title, detail)
}

func priceListProblem(status int, code, title, detail string) *priceListRefusal {
	s := int32(status)
	return &priceListRefusal{problem: &gen.PriceListProblem{Code: &code, Title: &title, Detail: &detail, Status: &s}}
}

func invalidPriceList(field, msg string) *priceListRefusal {
	return &priceListRefusal{errs: map[string][]string{field: {msg}}}
}

func revisionConflict() *priceListRefusal {
	return priceListConflict(codeRevisionConflict, "Changed by someone else",
		"This was changed after you opened it. Open it again and make your change there.")
}

func nameTaken(name string) *priceListRefusal {
	return priceListConflict(codePriceListNameTaken, "Name taken", fmt.Sprintf("Another price list is already named '%s'.", name))
}

func customersUnavailable() *priceListRefusal {
	return priceListProblem(http.StatusServiceUnavailable, codeDependencyUnavailable, "Customers is turned off",
		"The customers module is turned off, so customers and customer groups cannot be looked up.")
}

// refusalOf splits an error of a price list write into its refusal, when it is
// one, and any other error.
func refusalOf(err error) (*priceListRefusal, error) {
	var refused *priceListRefusal
	if errors.As(err, &refused) {
		return refused, nil
	}
	return nil, err
}

// validatePriceListName trims and bounds a list's name.
func validatePriceListName(raw string, errs map[string][]string) string {
	name := strings.TrimSpace(raw)
	switch {
	case name == "":
		errs["name"] = []string{"'name' is required."}
	case utf8.RuneCountInString(name) > priceListNameMaxLength:
		errs["name"] = []string{fmt.Sprintf("'name' must be at most %d characters.", priceListNameMaxLength)}
	}
	return name
}

// priceListPage is a list request's page and page size, or a message for the
// one out of range.
func priceListPage(page, pageSize *int32, errs map[string][]string) (p, size int32, offset int64) {
	p, size = 1, 25
	if page != nil {
		p = *page
	}
	if pageSize != nil {
		size = *pageSize
	}
	if p < 1 {
		errs["page"] = []string{fmt.Sprintf("'page' must be 1 or greater, but was %d.", p)}
	}
	if size < 1 || size > 100 {
		errs["pageSize"] = []string{fmt.Sprintf("'pageSize' must be between 1 and 100, but was %d.", size)}
	}
	return p, size, int64(p-1) * int64(size)
}

// searchPatterns is a search as an ILIKE pattern and as typed, nil when blank.
func searchPatterns(search *string) (pattern, exact *string) {
	if search == nil {
		return nil, nil
	}
	trimmed := strings.TrimSpace(*search)
	if trimmed == "" {
		return nil, nil
	}
	p := likePattern(trimmed)
	return &p, &trimmed
}

// priceListResponses is lists on the wire, without their groups and customers.
func priceListResponses(ctx context.Context, q *store.Queries, lists []store.ProductsPriceList) ([]gen.PriceListResponse, error) {
	out := make([]gen.PriceListResponse, 0, len(lists))
	if len(lists) == 0 {
		return out, nil
	}
	ids := make([]int32, len(lists))
	for i, l := range lists {
		ids[i] = l.ID
	}
	counts, err := q.PriceListCounts(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("products: count price lists' rows: %w", err)
	}
	byID := make(map[int32]store.PriceListCountsRow, len(counts))
	for _, c := range counts {
		byID[c.ID] = c
	}
	for _, l := range lists {
		c := byID[l.ID]
		out = append(out, gen.PriceListResponse{
			Id: l.ID, Name: l.Name, Currency: l.Currency, Audience: gen.PriceListResponseAudience(l.Audience),
			PricesIncludeVat: l.PricesIncludeVat, Archived: l.ArchivedAt != nil, Revision: l.Revision,
			RowCount: int32(c.RowCount), GroupCount: int32(c.GroupCount), CustomerCount: int32(c.CustomerCount),
			CreatedAt: l.CreatedAt, UpdatedAt: l.UpdatedAt,
		})
	}
	return out, nil
}

// priceListDetail is one list with, for a caller who may see customers, its
// groups and customers (price_list_audience.go).
func (s *server) priceListDetail(ctx context.Context, list store.ProductsPriceList) (gen.PriceListResponse, error) {
	q := store.New(s.deps.Pool)
	responses, err := priceListResponses(ctx, q, []store.ProductsPriceList{list})
	if err != nil {
		return gen.PriceListResponse{}, err
	}
	out := responses[0]
	if out.Groups, err = s.priceListGroups(ctx, q, list.ID); err != nil {
		return gen.PriceListResponse{}, err
	}
	if out.Customers, err = s.priceListCustomers(ctx, q, list.ID); err != nil {
		return gen.PriceListResponse{}, err
	}
	return out, nil
}

// writePriceList runs write in a transaction that holds the list's row, with
// the revision the caller read checked when it gave one, and answers the list
// as it then is.
func (s *server) writePriceList(ctx context.Context, id int32, expectedRevision *int32, write priceListWrite) (gen.PriceListResponse, *priceListRefusal, error) {
	return s.writePriceListAfter(ctx, id, expectedRevision, nil, write)
}

// priceListWrite writes a locked list and answers it as written.
type priceListWrite func(txq *store.Queries, list store.ProductsPriceList, w priceListWriter) (store.ProductsPriceList, error)

// writePriceListAfter is writePriceList with a step of the same transaction
// before the list is locked, when first is given.
func (s *server) writePriceListAfter(ctx context.Context, id int32, expectedRevision *int32, first func(txq *store.Queries) error, write priceListWrite) (gen.PriceListResponse, *priceListRefusal, error) {
	var written store.ProductsPriceList
	err := db.WithTx(ctx, s.deps.Pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		txq := store.New(tx)
		if first != nil {
			if err := first(txq); err != nil {
				return err
			}
		}
		list, err := lockPriceList(ctx, txq, id)
		if err != nil {
			return err
		}
		if expectedRevision != nil && *expectedRevision != list.Revision {
			return revisionConflict()
		}
		written, err = write(txq, list, s.priceListWriter(ctx))
		return err
	})
	if refused, err := refusalOf(err); refused != nil || err != nil {
		return gen.PriceListResponse{}, refused, err
	}
	out, err := s.priceListDetail(ctx, written)
	return out, nil, err
}

// priceListWriter is who writes, and when.
type priceListWriter struct {
	now time.Time
	by  uuid.UUID
}

func (s *server) priceListWriter(ctx context.Context) priceListWriter {
	principal, _ := contracts.PrincipalFrom(ctx)
	return priceListWriter{now: s.deps.Clock(), by: principal.UserID}
}

// lockPriceList takes the list FOR UPDATE, or answers errPriceListNotFound.
func lockPriceList(ctx context.Context, txq *store.Queries, id int32) (store.ProductsPriceList, error) {
	list, err := txq.LockPriceList(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return store.ProductsPriceList{}, errPriceListNotFound
	}
	if err != nil {
		return store.ProductsPriceList{}, fmt.Errorf("products: lock price list: %w", err)
	}
	return list, nil
}

// GetProductsPriceLists List price lists
// (GET /api/v1/products/price-lists)
func (s *server) GetProductsPriceLists(ctx context.Context, req gen.GetProductsPriceListsRequestObject) (gen.GetProductsPriceListsResponseObject, error) {
	errs := map[string][]string{}
	page, size, offset := priceListPage(req.Params.Page, req.Params.PageSize, errs)
	params := store.ListPriceListsParams{PageSize: size, RowOffset: offset}
	params.SearchPattern, _ = searchPatterns(req.Params.Search)
	if req.Params.Currency != nil {
		currency, msg := validateCurrency(*req.Params.Currency)
		if msg != "" {
			errs["currency"] = []string{msg}
		}
		params.Currency = &currency
	}
	if req.Params.Audience != nil {
		audience := string(*req.Params.Audience)
		if !req.Params.Audience.Valid() {
			errs["audience"] = []string{"'audience' must be 'everyone' or 'selected'."}
		}
		params.Audience = &audience
	}
	archived := false
	params.Archived = &archived
	if req.Params.Status != nil {
		switch *req.Params.Status {
		case gen.GetProductsPriceListsParamsStatusActive:
		case gen.GetProductsPriceListsParamsStatusArchived:
			archived = true
		case gen.GetProductsPriceListsParamsStatusAll:
			params.Archived = nil
		default:
			errs["status"] = []string{"'status' must be 'active', 'archived' or 'all'."}
		}
	}
	if len(errs) > 0 {
		return gen.GetProductsPriceLists400ApplicationProblemPlusJSONResponse(apicommon.ValidationProblem("Invalid query parameters", errs)), nil
	}

	q := store.New(s.deps.Pool)
	total, err := q.CountPriceLists(ctx, store.CountPriceListsParams{
		Archived: params.Archived, Currency: params.Currency, Audience: params.Audience, SearchPattern: params.SearchPattern,
	})
	if err != nil {
		return nil, fmt.Errorf("products: count price lists: %w", err)
	}
	rows, err := q.ListPriceLists(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("products: list price lists: %w", err)
	}
	lists := make([]store.ProductsPriceList, len(rows))
	for i, r := range rows {
		lists[i] = r.ProductsPriceList
	}
	data, err := priceListResponses(ctx, q, lists)
	if err != nil {
		return nil, err
	}
	return gen.GetProductsPriceLists200JSONResponse{Data: data, Pagination: apicommon.Pagination(page, size, int32(total))}, nil
}

// PostProductsPriceLists Create a price list
// (POST /api/v1/products/price-lists)
func (s *server) PostProductsPriceLists(ctx context.Context, req gen.PostProductsPriceListsRequestObject) (gen.PostProductsPriceListsResponseObject, error) {
	errs := map[string][]string{}
	name := validatePriceListName(req.Body.Name, errs)
	currency, msg := validateCurrency(req.Body.Currency)
	if msg != "" {
		errs["currency"] = []string{msg}
	}
	if !req.Body.Audience.Valid() {
		errs["audience"] = []string{fmt.Sprintf("'audience' must be 'everyone' or 'selected', but was '%s'.", req.Body.Audience)}
	}
	if len(errs) > 0 {
		return gen.PostProductsPriceLists400ApplicationProblemPlusJSONResponse(apicommon.ValidationProblem(invalidPriceListTitle, errs)), nil
	}

	w := s.priceListWriter(ctx)
	var created store.ProductsPriceList
	err := db.WithTx(ctx, s.deps.Pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		txq := store.New(tx)
		if err := txq.LockPriceListCreation(ctx); err != nil {
			return fmt.Errorf("products: lock price list creation: %w", err)
		}
		count, err := txq.CountAllPriceLists(ctx)
		if err != nil {
			return fmt.Errorf("products: count price lists: %w", err)
		}
		if count >= maxPriceLists {
			return priceListConflict(codeTooManyPriceLists, "Too many price lists",
				fmt.Sprintf("There can be at most %d price lists, archived ones included.", maxPriceLists))
		}
		created, err = txq.InsertPriceList(ctx, store.InsertPriceListParams{
			Name: name, Currency: currency, Audience: string(req.Body.Audience),
			PricesIncludeVat: req.Body.PricesIncludeVat != nil && *req.Body.PricesIncludeVat, Now: w.now, By: w.by,
		})
		if db.IsUniqueViolation(err, priceListNameIndex) {
			return nameTaken(name)
		}
		if err != nil {
			return fmt.Errorf("products: create price list: %w", err)
		}
		return nil
	})
	refused, err := refusalOf(err)
	if err != nil {
		return nil, err
	}
	if refused != nil {
		return gen.PostProductsPriceLists409ApplicationProblemPlusJSONResponse(*refused.problem), nil
	}
	out, err := s.priceListDetail(ctx, created)
	if err != nil {
		return nil, err
	}
	return gen.PostProductsPriceLists201JSONResponse(out), nil
}

// GetProductsPriceListsById Get a price list with its groups and customers
// (GET /api/v1/products/price-lists/{id})
func (s *server) GetProductsPriceListsById(ctx context.Context, req gen.GetProductsPriceListsByIdRequestObject) (gen.GetProductsPriceListsByIdResponseObject, error) {
	list, err := store.New(s.deps.Pool).GetPriceList(ctx, req.Id)
	if errors.Is(err, pgx.ErrNoRows) {
		return gen.GetProductsPriceListsById404Response{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("products: get price list: %w", err)
	}
	out, err := s.priceListDetail(ctx, list)
	if err != nil {
		return nil, err
	}
	return gen.GetProductsPriceListsById200JSONResponse(out), nil
}

// PutProductsPriceListsById Update a price list
// (PUT /api/v1/products/price-lists/{id})
//
// The currency and the VAT mode say what every row's amount means, so they
// cannot change once the list has rows (PU4).
func (s *server) PutProductsPriceListsById(ctx context.Context, req gen.PutProductsPriceListsByIdRequestObject) (gen.PutProductsPriceListsByIdResponseObject, error) {
	errs := map[string][]string{}
	name := validatePriceListName(req.Body.Name, errs)
	currency, msg := validateCurrency(req.Body.Currency)
	if msg != "" {
		errs["currency"] = []string{msg}
	}
	if len(errs) > 0 {
		return gen.PutProductsPriceListsById400ApplicationProblemPlusJSONResponse(apicommon.ValidationProblem(invalidPriceListTitle, errs)), nil
	}
	out, refused, err := s.writePriceList(ctx, req.Id, &req.Body.ExpectedRevision, func(txq *store.Queries, list store.ProductsPriceList, w priceListWriter) (store.ProductsPriceList, error) {
		if currency != list.Currency || req.Body.PricesIncludeVat != list.PricesIncludeVat {
			rows, err := txq.CountPriceListRows(ctx, list.ID)
			if err != nil {
				return list, fmt.Errorf("products: count price list rows: %w", err)
			}
			if rows > 0 {
				return list, priceListConflict(codePriceListHasRows, "Price list has rows",
					"The currency, and whether prices include VAT, cannot change while the list has rows.")
			}
		}
		updated, err := txq.UpdatePriceList(ctx, store.UpdatePriceListParams{
			ID: list.ID, Name: name, Currency: currency, PricesIncludeVat: req.Body.PricesIncludeVat, Now: w.now, By: w.by,
		})
		if db.IsUniqueViolation(err, priceListNameIndex) {
			return list, nameTaken(name)
		}
		if err != nil {
			return list, fmt.Errorf("products: update price list: %w", err)
		}
		return updated, nil
	})
	switch {
	case err != nil:
		return nil, err
	case refused != nil && refused.notFound:
		return gen.PutProductsPriceListsById404Response{}, nil
	case refused != nil:
		return gen.PutProductsPriceListsById409ApplicationProblemPlusJSONResponse(*refused.problem), nil
	}
	return gen.PutProductsPriceListsById200JSONResponse(out), nil
}

// setArchived archives or restores a list; one already so is answered as it is.
func (s *server) setArchived(ctx context.Context, id, expectedRevision int32, archived bool) (gen.PriceListResponse, *priceListRefusal, error) {
	return s.writePriceList(ctx, id, &expectedRevision, func(txq *store.Queries, list store.ProductsPriceList, w priceListWriter) (store.ProductsPriceList, error) {
		if (list.ArchivedAt != nil) == archived {
			return list, nil
		}
		params := store.SetPriceListArchivedParams{ID: list.ID, Now: w.now, By: w.by}
		if archived {
			params.ArchivedAt = &w.now
		}
		updated, err := txq.SetPriceListArchived(ctx, params)
		if db.IsUniqueViolation(err, priceListNameIndex) {
			return list, nameTaken(list.Name)
		}
		if err != nil {
			return list, fmt.Errorf("products: archive or restore price list: %w", err)
		}
		return updated, nil
	})
}

// PostProductsPriceListsByIdArchive Archive a price list
// (POST /api/v1/products/price-lists/{id}/archive)
func (s *server) PostProductsPriceListsByIdArchive(ctx context.Context, req gen.PostProductsPriceListsByIdArchiveRequestObject) (gen.PostProductsPriceListsByIdArchiveResponseObject, error) {
	out, refused, err := s.setArchived(ctx, req.Id, req.Body.ExpectedRevision, true)
	switch {
	case err != nil:
		return nil, err
	case refused != nil && refused.notFound:
		return gen.PostProductsPriceListsByIdArchive404Response{}, nil
	case refused != nil:
		return gen.PostProductsPriceListsByIdArchive409ApplicationProblemPlusJSONResponse(*refused.problem), nil
	}
	return gen.PostProductsPriceListsByIdArchive200JSONResponse(out), nil
}

// PostProductsPriceListsByIdRestore Restore an archived price list
// (POST /api/v1/products/price-lists/{id}/restore)
func (s *server) PostProductsPriceListsByIdRestore(ctx context.Context, req gen.PostProductsPriceListsByIdRestoreRequestObject) (gen.PostProductsPriceListsByIdRestoreResponseObject, error) {
	out, refused, err := s.setArchived(ctx, req.Id, req.Body.ExpectedRevision, false)
	switch {
	case err != nil:
		return nil, err
	case refused != nil && refused.notFound:
		return gen.PostProductsPriceListsByIdRestore404Response{}, nil
	case refused != nil:
		return gen.PostProductsPriceListsByIdRestore409ApplicationProblemPlusJSONResponse(*refused.problem), nil
	}
	return gen.PostProductsPriceListsByIdRestore200JSONResponse(out), nil
}

// DeleteProductsPriceListsById Delete a price list without rows
// (DELETE /api/v1/products/price-lists/{id})
func (s *server) DeleteProductsPriceListsById(ctx context.Context, req gen.DeleteProductsPriceListsByIdRequestObject) (gen.DeleteProductsPriceListsByIdResponseObject, error) {
	err := db.WithTx(ctx, s.deps.Pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		txq := store.New(tx)
		list, err := lockPriceList(ctx, txq, req.Id)
		if err != nil {
			return err
		}
		rows, err := txq.CountPriceListRows(ctx, list.ID)
		if err != nil {
			return fmt.Errorf("products: count price list rows: %w", err)
		}
		if rows > 0 {
			return priceListConflict(codePriceListHasRows, "Price list has rows",
				"Only a price list without rows can be deleted. Archive it instead, or remove its rows first.")
		}
		if err := txq.DeletePriceList(ctx, list.ID); err != nil {
			return fmt.Errorf("products: delete price list: %w", err)
		}
		return nil
	})
	refused, err := refusalOf(err)
	switch {
	case err != nil:
		return nil, err
	case refused != nil && refused.notFound:
		return gen.DeleteProductsPriceListsById404Response{}, nil
	case refused != nil:
		return gen.DeleteProductsPriceListsById409ApplicationProblemPlusJSONResponse(*refused.problem), nil
	}
	return gen.DeleteProductsPriceListsById204Response{}, nil
}
