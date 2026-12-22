// Replies being written, kept while the tab is open: switching conversations or
// pages and coming back finds the text again. Only in memory, never in browser
// storage: school computers are shared and answers can be sensitive.
import { newIdempotencyKey } from '../../wiadomosci/send';

/** The key goes with the text: repeating it after an error never sends twice. */
export type ReplyDraft = { body: string; key: string };

const drafts = new Map<string, ReplyDraft>();

export function draftOf(conversationId: string): ReplyDraft {
	return drafts.get(conversationId) ?? { body: '', key: newIdempotencyKey() };
}

export function keepDraft(conversationId: string, draft: ReplyDraft): void {
	if (draft.body === '') drafts.delete(conversationId);
	else drafts.set(conversationId, draft);
}

export function hasDrafts(): boolean {
	return drafts.size > 0;
}
