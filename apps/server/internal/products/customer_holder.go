package products

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/vantigo-io/vantigo/server/internal/contracts"
	"github.com/vantigo-io/vantigo/server/internal/module"
	"github.com/vantigo-io/vantigo/server/internal/products/store"
)

// customerReferenceKindPriceLists is the one kind of customer reference this
// module holds: the price lists a customer is on.
const customerReferenceKindPriceLists = "products.priceLists"

// customerReferenceHolder is this module's contracts.CustomerReferenceHolder
// (pricing and units design PU34): when two customers are merged, the survivor
// is on every price list the absorbed one was on.
type customerReferenceHolder struct {
	clock func() time.Time
}

var _ contracts.CustomerReferenceHolder = customerReferenceHolder{}

// newCustomerReferenceHolder is Module's CustomerReferences.
func newCustomerReferenceHolder(d module.Deps) contracts.CustomerReferenceHolder {
	return customerReferenceHolder{clock: d.Clock}
}

// RepointCustomer puts into on every price list that names from, inside the
// caller's transaction. A list that names both keeps into once and is counted:
// the count is the lists the absorbed customer was on. Each list's revision
// advances, so a page opened before the merge answers revision_conflict rather
// than writing the absorbed customer back. The survivor may end on more lists
// than before, and pays the lowest of them: a merge drops no agreement.
//
// A customer can be put on a list while it is being merged away, by a write
// that asked the directory before the merge committed. The two exclude each
// other on an advisory lock, each taking it before any price list: the write
// first, the merge then finds the row it added; the merge first, the write then
// finds the customer in price_list_merged_customers, recorded here in the
// merge's transaction, and refuses it. Nothing is left to do after either
// commit. The order cannot deadlock: a write holds nothing when it asks for the
// advisory lock and waits afterwards for its one list only, which no merge can
// hold meanwhile, and nothing else takes the advisory lock. Two merges take
// it at the same place in the holders' order.
func (h customerReferenceHolder) RepointCustomer(ctx context.Context, tx pgx.Tx, from, into int32) ([]contracts.RepointedReferences, error) {
	if from == into {
		return []contracts.RepointedReferences{{Kind: customerReferenceKindPriceLists}}, nil
	}
	q := store.New(tx)
	if err := q.LockPriceListCustomersForMerge(ctx); err != nil {
		return nil, fmt.Errorf("products: lock price lists' customers: %w", err)
	}
	if err := q.RecordMergedCustomer(ctx, store.RecordMergedCustomerParams{CustomerID: from, MergedInto: into}); err != nil {
		return nil, fmt.Errorf("products: record that customer %d was merged into %d: %w", from, into, err)
	}
	lists, err := q.LockCustomerPriceLists(ctx, from)
	if err != nil {
		return nil, fmt.Errorf("products: lock customer %d's price lists: %w", from, err)
	}
	if err := q.RepointPriceListCustomers(ctx, store.RepointPriceListCustomersParams{FromCustomerID: from, IntoCustomerID: into}); err != nil {
		return nil, fmt.Errorf("products: put customer %d on customer %d's price lists: %w", into, from, err)
	}
	moved, err := takeOffPriceLists(ctx, q, from, lists, h.clock())
	if err != nil {
		return nil, err
	}
	return []contracts.RepointedReferences{{Kind: customerReferenceKindPriceLists, Count: moved}}, nil
}

// takeOffPriceLists removes the customer from every price list and advances the
// locked lists' revisions, answering how many lists it was on.
func takeOffPriceLists(ctx context.Context, q *store.Queries, customerID int32, locked []int32, now time.Time) (int64, error) {
	n, err := q.RemoveCustomerFromPriceLists(ctx, customerID)
	if err != nil {
		return 0, fmt.Errorf("products: take customer %d off its price lists: %w", customerID, err)
	}
	if err := q.BumpPriceLists(ctx, store.BumpPriceListsParams{Now: now, Ids: locked}); err != nil {
		return 0, fmt.Errorf("products: advance customer %d's price lists: %w", customerID, err)
	}
	return n, nil
}
