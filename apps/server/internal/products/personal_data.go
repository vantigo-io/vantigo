package products

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vantigo-io/vantigo/server/internal/contracts"
	"github.com/vantigo-io/vantigo/server/internal/module"
	"github.com/vantigo-io/vantigo/server/internal/products/store"
)

// customerPersonalData is this module's contracts.CustomerPersonalData
// (pricing and units design PU34): the price lists a private person is on.
type customerPersonalData struct {
	pool  *pgxpool.Pool
	clock func() time.Time
}

var _ contracts.CustomerPersonalData = customerPersonalData{}

// newCustomerPersonalData is Module's CustomerPersonalData.
func newCustomerPersonalData(d module.Deps) contracts.CustomerPersonalData {
	return customerPersonalData{pool: d.Pool, clock: d.Clock}
}

type exportedPriceLists struct {
	PriceLists []exportedPriceList `json:"priceLists"`
}

type exportedPriceList struct {
	Name             string `json:"name"`
	Currency         string `json:"currency"`
	PricesIncludeVAT bool   `json:"pricesIncludeVat"`
	Archived         bool   `json:"archived"`
}

// ExportCustomerData names the lists that name the person, archived ones
// included; nil for a person on none. A group's list is not among them: the
// group is what Customers' own section says.
func (p customerPersonalData) ExportCustomerData(ctx context.Context, customerID int32) (any, error) {
	rows, err := store.New(p.pool).CustomerPriceListsForExport(ctx, customerID)
	if err != nil {
		return nil, fmt.Errorf("products: read customer %d's price lists: %w", customerID, err)
	}
	if len(rows) == 0 {
		return nil, nil
	}
	section := exportedPriceLists{PriceLists: make([]exportedPriceList, 0, len(rows))}
	for _, r := range rows {
		section.PriceLists = append(section.PriceLists, exportedPriceList{
			Name: r.Name, Currency: r.Currency, PricesIncludeVAT: r.PricesIncludeVat, Archived: r.ArchivedAt != nil,
		})
	}
	return section, nil
}

// EraseCustomerData takes the person off every price list, inside the
// anonymisation's transaction. The lists and their prices stay; a list a person
// was given as its name keeps it, as free text this module cannot tell from any
// other name.
func (p customerPersonalData) EraseCustomerData(ctx context.Context, tx pgx.Tx, customerID int32) ([]contracts.ErasedData, error) {
	q := store.New(tx)
	lists, err := q.LockCustomerPriceLists(ctx, customerID)
	if err != nil {
		return nil, fmt.Errorf("products: lock customer %d's price lists: %w", customerID, err)
	}
	n, err := takeOffPriceLists(ctx, q, customerID, lists, p.clock())
	if err != nil {
		return nil, err
	}
	return []contracts.ErasedData{{Kind: customerReferenceKindPriceLists, Count: n}}, nil
}
