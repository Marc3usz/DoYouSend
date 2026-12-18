// Package campaigns turns a confirmed message into a campaign: one outbound
// message in the conversation of every recipient, with one queued delivery per
// channel. Sending, retries and status reports belong to package outbox; the
// conversation threads to package conversations.
//
// Scope (description.md "Wysylka wiadomosci", "Statusy wysylki" and the two-way
// extension): resolving the selection (deduplicated, rule 6), planning channels
// and preferences, freezing the sender, the SMS number and the reply policy on
// the campaign, history and retry of failed deliveries.
//
// The HTTP contract keeps the 1.x names (/api/batches, BatchSummary, ...), so the
// history screens did not have to change with the 2.0 data model.
//
// Invariants: one recipient is never messaged twice in one campaign; a single
// recipient's failure never aborts the campaign; a campaign is immutable except
// for its status and retry counters.
package campaigns
