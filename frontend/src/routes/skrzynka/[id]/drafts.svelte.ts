// Replies being written, kept while the tab is open: switching conversations or
// pages and coming back finds the text again. Only in memory, never in browser
// storage: school computers are shared and answers can be sensitive.
import { newIdempotencyKey } from '../../wiadomosci/send';

/**
 * One reply being written. The same object is handed out every time the
 * conversation opens, so a reply that goes through while another conversation
 * is on the screen is also cleared for whoever came back in the meantime.
 */
export class ReplyDraft {
	body = $state('');
	/** Goes with the text: repeating it after an error never sends it twice. */
	key = $state(newIdempotencyKey());
	sending = $state(false);

	/** The text went out: the next one is a new reply. */
	sent() {
		this.body = '';
		this.key = newIdempotencyKey();
	}
}

const drafts = new Map<string, ReplyDraft>();

const idOf = (userId: string, conversationId: string) => `${userId}:${conversationId}`;

/** Does not store anything, so it is safe during server rendering. */
export function draftOf(userId: string, conversationId: string): ReplyDraft {
	return drafts.get(idOf(userId, conversationId)) ?? new ReplyDraft();
}

/** Remembers the draft; browser only. */
export function keepDraft(userId: string, conversationId: string, draft: ReplyDraft): void {
	drafts.set(idOf(userId, conversationId), draft);
}

/** Whether closing the tab would lose something. */
export function hasDrafts(): boolean {
	return [...drafts.values()].some((d) => d.body.trim() !== '');
}

/** Drops what another user left behind in this tab. */
export function keepDraftsOf(userId: string): void {
	for (const id of drafts.keys()) {
		if (!id.startsWith(`${userId}:`)) drafts.delete(id);
	}
}
