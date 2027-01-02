package customers

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/vantigo-io/vantigo/server/internal/contracts"
	"github.com/vantigo-io/vantigo/server/internal/customers/store"
	"github.com/vantigo-io/vantigo/server/internal/module"
)

// directory is this module's contracts.CustomerDirectory, the one sanctioned
// way another module reads customer data (.NET's ICustomerDirectory,
// SV/ApplicationServiceCollectionExtensions.cs:20-107). It is read-only and
// holds nothing but the queries: Compose builds it once, before any module
// mounts, and hands it to every module including this one.
type directory struct {
	q *store.Queries
}

var _ contracts.CustomerDirectory = (*directory)(nil)

// newDirectory is Module's Directory: the constructor Compose calls with the
// dependencies it was given.
func newDirectory(d module.Deps) contracts.CustomerDirectory {
	return &directory{q: store.New(d.Pool)}
}

// Customer looks up a customer by id, archived ones included: a supply period
// or a conversation can hold a reference to a customer that has since been
// archived, and must still be able to name it.
func (d *directory) Customer(ctx context.Context, id int32) (*contracts.CustomerEntry, error) {
	row, err := d.q.DirectoryCustomer(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("customers: directory customer: %w", err)
	}
	return &contracts.CustomerEntry{ID: row.ID, Name: row.Name, Archived: row.Archived,
		Group: groupEntry(row.GroupID, row.GroupName), MergedInto: row.MergedIntoCustomerID,
		BrandID: row.BrandID, GroupBrandID: row.GroupBrandID,
		IndustryCode: deref(row.IndustryCode)}, nil
}

// Customers looks up customers by id in one round trip, archived ones
// included — the batch twin of Customer, for a caller naming a whole page
// of customers rather than one per row. A nil or empty ids is an empty,
// non-nil result with no query made; a duplicate id in ids is tolerated
// since the row itself only exists once (DirectoryCustomers, queries/
// customers.sql).
func (d *directory) Customers(ctx context.Context, ids []int32) ([]contracts.CustomerEntry, error) {
	if len(ids) == 0 {
		return []contracts.CustomerEntry{}, nil
	}
	rows, err := d.q.DirectoryCustomers(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("customers: directory customers: %w", err)
	}
	entries := make([]contracts.CustomerEntry, 0, len(rows))
	for _, row := range rows {
		obligated, _ := bookkeepingObligated(creditFacts{
			settings:  creditSettings{BookkeepingObligatedOverride: row.BookkeepingObligatedOverride},
			hasRecord: row.HasRegistryRecord, vatRegistered: row.RegistryVatRegistered,
			businessRegistered: row.RegistryBusinessRegisterRegistered,
		})
		entries = append(entries, contracts.CustomerEntry{ID: row.ID, Name: row.Name, Archived: row.Archived,
			Group: groupEntry(row.GroupID, row.GroupName), MergedInto: row.MergedIntoCustomerID,
			BrandID: row.BrandID, GroupBrandID: row.GroupBrandID,
			IndustryCode: deref(row.IndustryCode), BookkeepingObligated: obligated})
	}
	return entries, nil
}

// CustomersByLegalID finds the customers holding each organisation number in
// ids, in one round trip (energy import design D4), keyed by the id as given.
// The inputs are normalised the way validateLegalIdentity stored the column —
// the country trimmed and lower-cased, the id without whitespace — so the
// query compares as stored and keeps ix_customers_legal_identity
// (DirectoryCustomersByLegalID, queries/customers.sql). Two ids that normalise
// alike ("923 609 016", "923609016") each get the same customers; one that
// normalises to nothing, or that nobody holds, is absent. Archived and
// merged-away holders are returned as they are, for the caller to judge.
func (d *directory) CustomersByLegalID(ctx context.Context, country string, ids []string) (map[string][]contracts.CustomerEntry, error) {
	result := map[string][]contracts.CustomerEntry{}
	given := map[string][]string{} // normalised id → the ids as given
	normalised := make([]string, 0, len(ids))
	for _, id := range ids {
		n := stripWhitespace(id)
		if n == "" {
			continue
		}
		if _, seen := given[n]; !seen {
			normalised = append(normalised, n)
		}
		if !slices.Contains(given[n], id) {
			given[n] = append(given[n], id)
		}
	}
	if len(normalised) == 0 {
		return result, nil
	}
	rows, err := d.q.DirectoryCustomersByLegalID(ctx, store.DirectoryCustomersByLegalIDParams{
		Country: strings.ToLower(strings.TrimSpace(country)), LegalIds: normalised,
	})
	if err != nil {
		return nil, fmt.Errorf("customers: directory customers by legal id: %w", err)
	}
	for _, row := range rows {
		entry := contracts.CustomerEntry{ID: row.ID, Name: row.Name, Archived: row.Archived,
			Group: groupEntry(row.GroupID, row.GroupName), MergedInto: row.MergedIntoCustomerID,
			BrandID: row.BrandID, GroupBrandID: row.GroupBrandID,
			IndustryCode: deref(row.IndustryCode)}
		for _, id := range given[deref(row.LegalID)] {
			result[id] = append(result[id], entry)
		}
	}
	return result, nil
}

// groupEntry is a directory row's group, nil when the customer belongs to none.
// Shared by Customer and Customers so the single lookup and the batch can never
// answer differently about the same customer.
func groupEntry(id *uuid.UUID, name *string) *contracts.CustomerGroupEntry {
	if id == nil {
		return nil
	}
	return &contracts.CustomerGroupEntry{ID: *id, Name: deref(name)}
}

// Groups looks up customer groups by id in one round trip, by name then id; a
// deleted group is absent.
func (d *directory) Groups(ctx context.Context, ids []uuid.UUID) ([]contracts.CustomerGroupEntry, error) {
	entries := make([]contracts.CustomerGroupEntry, 0, len(ids))
	if len(ids) == 0 {
		return entries, nil
	}
	rows, err := d.q.DirectoryGroups(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("customers: directory groups: %w", err)
	}
	for _, row := range rows {
		entries = append(entries, contracts.CustomerGroupEntry{ID: row.ID, Name: row.Name})
	}
	return entries, nil
}

// Contact looks up a contact by id.
func (d *directory) Contact(ctx context.Context, id int32) (*contracts.ContactEntry, error) {
	row, err := d.q.DirectoryContact(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("customers: directory contact: %w", err)
	}
	return &contracts.ContactEntry{ID: row.ID, FirstName: row.FirstName, LastName: row.LastName, Email: row.Email}, nil
}

// ContactsByEmail finds every contact reachable at email, each with the
// customers that match makes candidates. The address is trimmed and
// lower-cased first, as .NET normalised it before comparing. More than one
// match is ambiguous, and resolving it is the caller's business, not the
// directory's.
func (d *directory) ContactsByEmail(ctx context.Context, email string) ([]contracts.ContactMatch, error) {
	rows, err := d.q.DirectoryContactsByEmail(ctx, normalizeEmail(email))
	if err != nil {
		return nil, fmt.Errorf("customers: directory contacts by email: %w", err)
	}
	matches := make([]contracts.ContactMatch, 0, len(rows))
	for _, row := range rows {
		matches = append(matches, contracts.ContactMatch{
			ContactID:            row.ContactID,
			CandidateCustomerIDs: row.CandidateCustomerIds,
		})
	}
	return matches, nil
}

// normalizeEmail is the comparison form of an address: trimmed and
// lower-cased, .NET's Trim().ToLowerInvariant().
func normalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

// ContactsForCustomer lists the customer's contacts that have an address of
// their own, by last name then first name (DirectoryContactsForCustomer). The
// address is the contact's own, the one Contact answers, never the
// association's customer-specific one: a caller resolves what it picked here
// by the contact's id later (the calendar reads Contact at send time), and
// an address only the association carries would vanish between the two. An
// unknown customer is simply one with no contacts.
func (d *directory) ContactsForCustomer(ctx context.Context, customerID int32) ([]contracts.ContactEntry, error) {
	rows, err := d.q.DirectoryContactsForCustomer(ctx, customerID)
	if err != nil {
		return nil, fmt.Errorf("customers: directory contacts for customer: %w", err)
	}
	contacts := make([]contracts.ContactEntry, 0, len(rows))
	for _, row := range rows {
		contacts = append(contacts, contracts.ContactEntry{ID: row.ID, FirstName: row.FirstName, LastName: row.LastName, Email: row.Email})
	}
	return contacts, nil
}

// BillingProfile is what an invoice needs to know about a customer, already
// resolved (contracts.CustomerDirectory's own doc comment): two queries —
// the customer row with billing, identity and contact columns
// (DirectoryBillingProfile), and the resolved invoice address
// (DirectoryInvoiceAddress) — then resolveBillingProfile, one pure function
// that applies every resolution rule. The first query also carries the
// customer's group's default payment term (customer groups design D4).
func (d *directory) BillingProfile(ctx context.Context, id int32, opts contracts.BillingProfileOptions) (*contracts.CustomerBillingProfile, error) {
	row, err := d.q.DirectoryBillingProfile(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("customers: directory billing profile: %w", err)
	}

	var invoiceAddress *contracts.CustomerAddressEntry
	addr, err := d.q.DirectoryInvoiceAddress(ctx, id)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		// Neither a primary invoice nor a primary postal address: D3's
		// resolution rule found nothing, and invoiceAddress stays nil.
	case err != nil:
		return nil, fmt.Errorf("customers: directory invoice address: %w", err)
	default:
		invoiceAddress = &contracts.CustomerAddressEntry{
			Label: deref(addr.Label), Line1: addr.Line1, Line2: deref(addr.Line2),
			PostalCode: deref(addr.PostalCode), City: deref(addr.City), Region: deref(addr.Region), Country: addr.Country,
		}
	}

	defaultBillRate, err := floatPtrFromNumeric(row.DefaultBillRate)
	if err != nil {
		return nil, err
	}
	profile := billingProfileFromRow(row.InvoiceEmail, row.ReminderEmail, row.PaymentTermsDays,
		row.Currency, row.Language, row.InvoiceDelivery, row.ReminderDelivery, row.PeppolID, row.Gln, row.BuyerReference, defaultBillRate)
	identity := identityFromRow(row.LegalCountry, row.LegalID, row.LegalName, row.LegalSource, row.LegalType)

	resolved := resolveBillingProfile(row.ID, row.CustomerNumber, row.Name, row.Type, row.Archived,
		identity, row.Email, profile, row.GroupDefaultPaymentTermsDays, invoiceAddress)
	// The two facts every gate Invoices keeps reads (invoices foundation
	// design D10): nothing to resolve, so they pass straight through.
	resolved.Status = row.Status
	resolved.MergedInto = row.MergedIntoCustomerID
	// The phone and a person's date of birth (invoices phase 6 reading 16),
	// what Invoices finds a person for eFaktura by: passed through too.
	resolved.Phone = deref(row.Phone)
	if row.DateOfBirth.Valid {
		dob := row.DateOfBirth.Time
		resolved.DateOfBirth = &dob
	}
	// The credit half (invoices phase 6 design I37, I38): the derived
	// bookkeeping obligation and the credit limit, a third read.
	facts, err := readCreditFacts(ctx, d.q, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	resolved.BookkeepingObligated, resolved.BookkeepingObligatedSource = bookkeepingObligated(facts)
	resolved.CreditLimit = facts.settings.CreditLimit
	resolved.VATRegistered = facts.vatRegistered != nil && *facts.vatRegistered

	// The delivery addresses and the contacts, only for a caller that asks
	// (orders design O10): an invoice pays nothing for them.
	if opts.WithDelivery {
		rows, err := d.q.DirectoryDeliveryAddresses(ctx, id)
		if err != nil {
			return nil, fmt.Errorf("customers: directory delivery addresses: %w", err)
		}
		resolved.DeliveryAddresses = make([]contracts.CustomerAddressEntry, 0, len(rows))
		for _, a := range rows {
			resolved.DeliveryAddresses = append(resolved.DeliveryAddresses, contracts.CustomerAddressEntry{
				ID: a.ID, Type: a.Type, Label: deref(a.Label), Line1: a.Line1, Line2: deref(a.Line2),
				PostalCode: deref(a.PostalCode), City: deref(a.City), Region: deref(a.Region), Country: a.Country,
			})
		}
	}
	if opts.WithContacts {
		rows, err := d.q.DirectoryBillingContacts(ctx, id)
		if err != nil {
			return nil, fmt.Errorf("customers: directory billing contacts: %w", err)
		}
		resolved.Contacts = make([]contracts.CustomerContactEntry, 0, len(rows))
		for _, c := range rows {
			name := c.FirstName
			if m := deref(c.MiddleName); m != "" {
				name += " " + m
			}
			resolved.Contacts = append(resolved.Contacts, contracts.CustomerContactEntry{
				ID: c.ID, Name: name + " " + c.LastName, Email: c.Email, Phone: c.Phone, Roles: c.Roles,
			})
		}
	}
	return resolved, nil
}

// resolveBillingProfile is contracts.CustomerDirectory.BillingProfile's one
// resolution function (invoice-ready customer design D5): every rule the
// interface's own doc comment promises, applied once here so no consumer
// ever re-derives an invoice email, a reminder email or a Peppol id for
// itself. It takes the same billingProfile and *legalIdentity value objects
// billing_profile.go itself builds from a customer row
// (billingProfileFromRow, identityFromRow) — which is what makes it
// unit-testable with plain structs, no database required by the test.
//
//   - InvoiceEmail: the billing profile's own invoiceEmail, else the
//     customer's own contact-info email, else "".
//   - ReminderEmail: the billing profile's own reminderEmail, else the
//     InvoiceEmail just resolved above — reminders fall back to where an
//     invoice would go, never straight to the contact-info email.
//   - PeppolID: the billing profile's own explicit peppolId, else
//     derivedPeppolID(identity, customerType) (billing_values.go, final
//     review fix I1 — the one predicate billingWarnings's ehf_without_
//     recipient check now shares, so the two can never disagree about
//     whether a recipient exists), else "".
//   - PaymentTermsDays: the billing profile's own paymentTermsDays, else the
//     customer's GROUP's default (customer groups design D4), else nil. The
//     first field here with a THREE-level chain, and the only one that inherits
//     from a group at all: currency, language and the delivery methods stay
//     "not decided here" until somebody asks for a default. nil out means
//     nobody decided, which is what every consumer already reads nil as — a
//     group with no default of its own and no group at all are the same answer.
//   - DefaultBillRate: the billing profile's own defaultBillRate, else nil
//     (customers bill-rate design D2) — no group tier, so it passes through
//     like Currency, the currency it is quoted in. Time's rate chain reads it.
func resolveBillingProfile(id int32, customerNumber int64, name, customerType string, archived bool,
	identity *legalIdentity, contactEmail *string, profile billingProfile, groupDefaultPaymentTermsDays *int32,
	invoiceAddress *contracts.CustomerAddressEntry,
) *contracts.CustomerBillingProfile {
	invoiceEmail := deref(profile.InvoiceEmail)
	if invoiceEmail == "" {
		invoiceEmail = deref(contactEmail)
	}
	reminderEmail := deref(profile.ReminderEmail)
	if reminderEmail == "" {
		reminderEmail = invoiceEmail
	}

	peppolID := deref(profile.PeppolID)
	if peppolID == "" {
		peppolID = derivedPeppolID(identity, customerType)
	}

	// A nil check, not a zero check: 0 days is "due on receipt", a decision the
	// group must not override.
	paymentTermsDays := profile.PaymentTermsDays
	if paymentTermsDays == nil {
		paymentTermsDays = groupDefaultPaymentTermsDays
	}

	var legalCountry, legalID, legalName string
	if identity != nil {
		legalCountry, legalID, legalName = identity.Country, identity.ID, identity.Name
	}

	return &contracts.CustomerBillingProfile{
		ID: id, CustomerNumber: customerNumber, Name: name, Type: customerType, Archived: archived,
		LegalCountry:     legalCountry,
		LegalID:          legalID,
		LegalName:        legalName,
		InvoiceAddress:   invoiceAddress,
		InvoiceEmail:     invoiceEmail,
		ReminderEmail:    reminderEmail,
		PaymentTermsDays: paymentTermsDays,
		Currency:         deref(profile.Currency),
		Language:         deref(profile.Language),
		InvoiceDelivery:  deref(profile.InvoiceDelivery),
		ReminderDelivery: deref(profile.ReminderDelivery),
		PeppolID:         peppolID,
		GLN:              deref(profile.Gln),
		BuyerReference:   deref(profile.BuyerReference),
		DefaultBillRate:  profile.DefaultBillRate,
	}
}
