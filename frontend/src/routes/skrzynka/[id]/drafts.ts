// Replies being written, kept while the tab is open: switching conversations or
// pages and coming back finds the text again. Only in memory, never in browser
// storage: school computers are shared and answers can be sensitive.
import { newIdempotencyKey } from '../../wiadomosci/send';

/** The key goes with the text: repeating it after an error never sends twice. */
export type ReplyDraft = { body: string; key: string };

const drafts = new Map<string, ReplyDraft>();

/** `id` names the user and the conversation, so nobody finds another's draft. */
export function draftOf(id: string): ReplyDraft {
	return drafts.get(id) ?? { body: '', key: newIdempotencyKey() };
}

export function keepDraft(id: string, draft: ReplyDraft): void {
	if (draft.body === '') drafts.delete(id);
	else drafts.set(id, draft);
	if (typeof window === 'undefined') return;
	// Closing the tab would lose them, whichever page is open by then.
	if (drafts.size > 0) window.addEventListener('beforeunload', warn);
	else window.removeEventListener('beforeunload', warn);
}

export function hasDrafts(): boolean {
	return drafts.size > 0;
}

function warn(e: BeforeUnloadEvent): void {
	e.preventDefault();
}
