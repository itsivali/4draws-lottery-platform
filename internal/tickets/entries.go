package tickets

import (
	"errors"
	"slices"
)

// MaxEntryNo is the largest draw-entry number a period can hand out (8 digits, ADR 0060).
const MaxEntryNo = 99_999_999

// ErrEntryNumbersExhausted means a period has handed out every draw-entry number it can.
var ErrEntryNumbersExhausted = errors.New("tickets: no draw-entry numbers left in this period")

// PlanEntryNos gives each of quantity tickets one draw-entry number in each of the purchase's physical periods, so that
// the numbers on one ticket all differ (owner, 2026-12-16). last holds each period's counter as locked by the purchase,
// in the fixed order of the draw types (daily, weekly, monthly, quarterly; drand periods left out, as they are numbered
// at their freeze).
//
// Ticket by ticket, period by period, a ticket takes its period's next number; when that number is already one of the
// same ticket's earlier numbers, it is skipped and the next one taken. A skipped number is never handed out (not to
// this purchase's next ticket, nor to any later purchase): the counter moves past it, so it is a gap in the period
// exactly like a refunded ticket's number. Numbers within a period therefore stay in purchase order, unique within
// the period, and each counter depends only on its own period's sales and on the same tickets' other numbers.
//
// It returns nos[ticket][period] and each period's new last number. It is deterministic: the same counters and
// quantity always give the same numbers.
func PlanEntryNos(last []int32, quantity int) (nos [][]int32, newLast []int32, err error) {
	next := make([]int64, len(last))
	for i, l := range last {
		next[i] = int64(l) + 1
	}
	nos = make([][]int32, quantity)
	for k := range nos {
		mine := make([]int32, 0, len(last))
		for i := range last {
			n := next[i]
			for {
				if n < 1 || n > MaxEntryNo {
					return nil, nil, ErrEntryNumbersExhausted
				}
				if !slices.Contains(mine, int32(n)) {
					break
				}
				n++ // a number this ticket already holds in another draw: skipped, never handed out
			}
			mine = append(mine, int32(n))
			next[i] = n + 1
		}
		nos[k] = mine
	}
	newLast = make([]int32, len(last))
	for i := range last {
		if l := next[i] - 1; l >= 0 && l <= MaxEntryNo {
			newLast[i] = int32(l)
		}
	}
	return nos, newLast, nil
}
