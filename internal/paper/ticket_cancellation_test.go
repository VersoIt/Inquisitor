package paper_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/VersoIt/Inquisitor/internal/paper"
)

func TestTicketCancellationRequiresScopedImmutableAudit(t *testing.T) {
	ticket := validOrderTicket()
	c := paper.TicketCancellation{TicketID: ticket.TicketID, ValidationID: ticket.ValidationID, CancelledBy: "operator", Reason: "stale decision", CancelledAt: ticket.CreatedAt.UTC().Truncate(time.Microsecond)}
	if err := paper.ValidateTicketCancellationForTicket(c, ticket); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		change func(*paper.TicketCancellation)
	}{
		{"missing ticket", func(c *paper.TicketCancellation) { c.TicketID = "" }},
		{"missing validation", func(c *paper.TicketCancellation) { c.ValidationID = "" }},
		{"unbounded ticket", func(c *paper.TicketCancellation) { c.TicketID = strings.Repeat("t", 257) }},
		{"padded validation", func(c *paper.TicketCancellation) { c.ValidationID = " padded " }},
		{"foreign validation", func(c *paper.TicketCancellation) { c.ValidationID = "foreign" }},
		{"actor absent", func(c *paper.TicketCancellation) { c.CancelledBy = "" }},
		{"actor padded", func(c *paper.TicketCancellation) { c.CancelledBy = " actor " }},
		{"actor unbounded", func(c *paper.TicketCancellation) { c.CancelledBy = strings.Repeat("a", 257) }},
		{"reason absent", func(c *paper.TicketCancellation) { c.Reason = "" }},
		{"reason padded", func(c *paper.TicketCancellation) { c.Reason = " reason " }},
		{"reason unbounded", func(c *paper.TicketCancellation) { c.Reason = strings.Repeat("x", 2001) }},
		{"missing time", func(c *paper.TicketCancellation) { c.CancelledAt = time.Time{} }},
		{"before ticket", func(c *paper.TicketCancellation) { c.CancelledAt = c.CancelledAt.Add(-time.Microsecond) }},
		{"submicrosecond", func(c *paper.TicketCancellation) { c.CancelledAt = c.CancelledAt.Add(time.Nanosecond) }},
		{"non UTC", func(c *paper.TicketCancellation) { c.CancelledAt = c.CancelledAt.In(time.FixedZone("local", 3*3600)) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bad := c
			tc.change(&bad)
			if err := paper.ValidateTicketCancellationForTicket(bad, ticket); err == nil {
				t.Fatal("invalid cancellation accepted")
			}
		})
	}
	retry := c
	retry.CancelledAt = retry.CancelledAt.Add(time.Hour)
	if !paper.SameTicketCancellationRequest(c, retry) {
		t.Fatal("server retry time changed intent")
	}
	retry.Reason = "different"
	if paper.SameTicketCancellationRequest(c, retry) {
		t.Fatal("changed reason treated as retry")
	}
}

func TestTicketCancellationAuditBoundsAreBytes(t *testing.T) {
	ticket := validOrderTicket()
	c := paper.TicketCancellation{TicketID: ticket.TicketID, ValidationID: ticket.ValidationID, CancelledBy: strings.Repeat("a", 256), Reason: strings.Repeat("r", 2000), CancelledAt: ticket.CreatedAt}
	if err := paper.ValidateTicketCancellationForTicket(c, ticket); err != nil {
		t.Fatal(err)
	}
	c.CancelledBy = strings.Repeat("\u0410", 129)
	if err := paper.ValidateTicketCancellation(c); err == nil {
		t.Fatal("character count bypassed byte bound")
	}
}

func TestAccountCancellationCountsReleaseOnlyUnfilledInventory(t *testing.T) {
	now := time.Date(2026, 11, 13, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name      string
		inventory paper.AccountInventory
		valid     bool
		ready     bool
	}{
		{"cancelled", paper.AccountInventory{Tickets: 1, CancelledTickets: 1}, true, true},
		{"still pending", paper.AccountInventory{Tickets: 2, CancelledTickets: 1, PendingTickets: 1}, true, false},
		{"double counted filled", paper.AccountInventory{Tickets: 1, Fills: 1, CancelledTickets: 1}, false, false},
		{"negative cancellation", paper.AccountInventory{CancelledTickets: -1}, false, false},
		{"more cancelled than tickets", paper.AccountInventory{Tickets: 1, CancelledTickets: 2}, false, false},
		{"pending formula unchanged", paper.AccountInventory{Tickets: 1, CancelledTickets: 1, PendingTickets: 1}, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ledger := accountLedger(t, nil, nil)
			ledger.Inventory = tc.inventory
			got, err := paper.BuildAccountSnapshot(ledger, now)
			if (err == nil) != tc.valid || err == nil && got.FlatLedgerReady != tc.ready {
				t.Fatalf("snapshot %+v %v", got, err)
			}
		})
	}
	raw, err := json.Marshal(paper.AccountInventory{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "CancelledTickets") {
		t.Fatal("zero cancellation count changes historical JSON")
	}
}
