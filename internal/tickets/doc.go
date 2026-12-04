// Package tickets sells numbered raffle tickets (ADR 0043). A purchase buys one or more tickets at the price of the
// configuration version in force, in one transaction or not at all: the wallet is debited, each ticket gets a random
// public number, enters the day's, week's, month's and quarter's draw, and its price is allocated to the four jackpots
// and the operator by two balanced journals. The same idempotency key never charges twice.
package tickets
