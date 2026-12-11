package ledger

import (
	"errors"
	"fmt"
)

// Split is how a ticket's price is allocated (tickets.ticket_configs): one amount per jackpot and the operator's
// share. Its parts sum to the price.
type Split struct {
	Daily, Weekly, Monthly, Quarterly, Operator int64
	// Charity is set aside for charity from every ticket (ADR 0058; LN 112 reg 27) and owed until paid over.
	Charity int64
}

// Total is the price the split allocates.
func (s Split) Total() int64 {
	return s.Daily + s.Weekly + s.Monthly + s.Quarterly + s.Operator + s.Charity
}

// ByPool returns the amount allocated to each jackpot.
func (s Split) ByPool() map[string]int64 {
	return map[string]int64{"daily": s.Daily, "weekly": s.Weekly, "monthly": s.Monthly, "quarterly": s.Quarterly}
}

// Validate checks every part is non-negative and the total is a valid amount.
func (s Split) Validate() error {
	for _, v := range []int64{s.Daily, s.Weekly, s.Monthly, s.Quarterly, s.Operator, s.Charity} {
		if v < 0 {
			return errors.New("ledger: a split part is negative")
		}
	}
	return positive(s.Total())
}

// TicketPurchase debits the player's wallet for a ticket into the ticket sales clearing account, from which
// TicketAllocation distributes it in the same transaction (ADR 0043).
func TicketPurchase(ticketID, user string, price int64) (Posting, error) {
	if err := positive(price); err != nil {
		return Posting{}, err
	}
	return build("ticket_purchase", "ticket", ticketID, user, []WalletTx{{Kind: "ticket", AmountKES: -price}},
		d(WalletLiability, price, user), c(TicketSalesClearing, price, ""))
}

// TicketAllocation allocates a ticket's proceeds, once, from the clearing account to the four jackpots, the
// operator's revenue and the charity share owed, as the configuration version the ticket was sold under says.
func TicketAllocation(ticketID string, s Split) (Journal, error) {
	if err := s.Validate(); err != nil {
		return Journal{}, err
	}
	entries := []Entry{d(TicketSalesClearing, s.Total(), "")}
	for _, p := range Pools {
		entries = append(entries, c(prizePools[p], s.ByPool()[p], ""))
	}
	entries = append(entries, c(TicketRevenue, s.Operator, ""), c(CharityPayable, s.Charity, ""))
	post, err := build("ticket_allocation", "ticket", ticketID, "", nil, entries...)
	return post.Journal, err
}

// TicketRefund returns a refunded ticket's price to the wallet, taking back exactly what its allocation gave each
// jackpot, the operator and charity. It is only allowed while the ticket's draws are open (the caller checks).
func TicketRefund(ticketID, user string, s Split, reason string) (Posting, error) {
	if err := s.Validate(); err != nil {
		return Posting{}, err
	}
	entries := make([]Entry, 0, 7)
	for _, p := range Pools {
		entries = append(entries, d(prizePools[p], s.ByPool()[p], ""))
	}
	entries = append(entries, d(TicketRevenue, s.Operator, ""), d(CharityPayable, s.Charity, ""), c(WalletLiability, s.Total(), user))
	post, err := build("ticket_refund", "ticket", ticketID, user, []WalletTx{{Kind: "ticket_refund", AmountKES: s.Total()}}, entries...)
	post.Journal.Description = reason
	return post, err
}

// Jackpot funding types (ADR 0044).
const (
	FundingOpening    = "opening"
	FundingAdditional = "additional"
)

// JackpotFunding records money the company commits to a jackpot, entered manually and not independently verified
// (ADR 0044): the company's expense, the jackpot's credit.
func JackpotFunding(fundingID, pool, fundingType string, amount int64, description string) (Journal, error) {
	acct, ok := prizePools[pool]
	if !ok {
		return Journal{}, fmt.Errorf("ledger: unknown pool %q", pool)
	}
	if fundingType != FundingOpening && fundingType != FundingAdditional {
		return Journal{}, fmt.Errorf("ledger: unknown funding type %q", fundingType)
	}
	if err := positive(amount); err != nil {
		return Journal{}, err
	}
	post, err := build("jackpot_funding_"+fundingType, "jackpot_funding", fundingID, "", nil,
		d(JackpotFundingAcct, amount, ""), c(acct, amount, ""))
	post.Journal.Description = description
	return post.Journal, err
}

// JackpotFundingReversal reverses a funding entry recorded by mistake, with its reason.
func JackpotFundingReversal(fundingID, pool string, amount int64, reason string) (Journal, error) {
	acct, ok := prizePools[pool]
	if !ok {
		return Journal{}, fmt.Errorf("ledger: unknown pool %q", pool)
	}
	if err := positive(amount); err != nil {
		return Journal{}, err
	}
	post, err := build("jackpot_funding_reversal", "jackpot_funding", fundingID, "", nil,
		d(acct, amount, ""), c(JackpotFundingAcct, amount, ""))
	post.Journal.Description = reason
	return post.Journal, err
}

func drawJournal(kind, drawID, pool string, amount int64, from, to map[string]string) (Journal, error) {
	f, ok := from[pool]
	if !ok {
		return Journal{}, fmt.Errorf("ledger: unknown pool %q", pool)
	}
	if err := positive(amount); err != nil {
		return Journal{}, err
	}
	post, err := build(kind, "draw", drawID, "", nil, d(f, amount, ""), c(to[pool], amount, ""))
	return post.Journal, err
}

// PrizeReservation sets aside, when a draw freezes, its prize fund and the company's share from the jackpot.
func PrizeReservation(drawID, pool string, amount int64) (Journal, error) {
	return drawJournal("prize_reservation", drawID, pool, amount, prizePools, prizeReserved)
}

// PrizeReservationRelease returns a voided draw's reservation to the jackpot (its re-run reserves again).
func PrizeReservationRelease(drawID, pool string, amount int64) (Journal, error) {
	return drawJournal("prize_reservation_release", drawID, pool, amount, prizeReserved, prizePools)
}

// JackpotCarryForward returns to the jackpot what an approved draw reserved but could not award (fewer winning
// players than ranks).
func JackpotCarryForward(drawID, pool string, amount int64) (Journal, error) {
	return drawJournal("jackpot_carry_forward", drawID, pool, amount, prizeReserved, prizePools)
}

// PrizeAward, on a draw's approval, moves the awarded prizes from its reservation to what is owed to the winners and
// the company's share to its revenue.
func PrizeAward(drawID, pool string, awarded, company int64) (Journal, error) {
	res, ok := prizeReserved[pool]
	if !ok {
		return Journal{}, fmt.Errorf("ledger: unknown pool %q", pool)
	}
	if awarded < 0 || company < 0 {
		return Journal{}, errors.New("ledger: negative award")
	}
	if err := positive(awarded + company); err != nil {
		return Journal{}, err
	}
	post, err := build("prize_award", "draw", drawID, "", nil,
		d(res, awarded+company, ""), c(prizesPayable[pool], awarded, ""), c(JackpotCompanyShare, company, ""))
	return post.Journal, err
}

// SandboxTestCredit credits a player's wallet with test money from SANDBOX_TEST_CREDITS (ADR 0052): sandbox mode only,
// never real money. The reason is the journal's description.
func SandboxTestCredit(creditID, user string, amount int64, reason string) (Posting, error) {
	if err := positive(amount); err != nil {
		return Posting{}, err
	}
	post, err := build("test_credit", "test_credit", creditID, user, []WalletTx{{Kind: "test_credit", AmountKES: amount}},
		d(SandboxTestMoney, amount, ""), c(WalletLiability, amount, user))
	post.Journal.Description = reason
	return post, err
}
