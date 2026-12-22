// What can be done to a conversation from the list, the open thread and the
// keyboard, each with "Cofnij" where it can be undone.
import { goto } from '$app/navigation';
import { page } from '$app/state';
import {
	markUnread,
	updateConversation,
	type ConversationState,
	type ConversationSummary
} from '$lib/api/conversations';
import { errorBody } from '$lib/api/errors';
import { toast } from '$lib/components/feedback.svelte';
import { refreshInbox } from '$lib/inbox/refresh';
import { neighbourId, personText } from './format';

type Target = Pick<
	ConversationSummary,
	'id' | 'state' | 'recipientName' | 'unknownAddress' | 'lastInboundAt'
>;

/** The list and the threads share the filters in the address, so the list
 *  beside an open thread stays as it was. */
export const listHref = () => `/skrzynka${page.url.search}`;
export const threadHref = (id: string) => `/skrzynka/${id}${page.url.search}`;

const done: Record<ConversationState, string> = {
	open: 'rozmowa otwarta ponownie',
	closed: 'rozmowa zamknięta',
	archived: 'rozmowa w archiwum'
};

async function setState(id: string, state: ConversationState): Promise<boolean> {
	try {
		await updateConversation(id, { state });
	} catch (err) {
		toast(
			errorBody(err)?.code === 'conflict'
				? 'Ta osoba ma już otwartą rozmowę z tym samym nauczycielem.'
				: 'Nie udało się zmienić rozmowy.',
			'error'
		);
		return false;
	}
	await refreshInbox();
	return true;
}

/** Changes the state and offers to undo it. Returns whether it worked. */
export async function changeState(c: Target, state: ConversationState): Promise<boolean> {
	const before = c.state;
	if (before === state) return true;
	if (!(await setState(c.id, state))) return false;
	toast(`${personText(c)}: ${done[state]}.`, 'success', {
		label: 'Cofnij',
		run: () => void setState(c.id, before)
	});
	return true;
}

/** Archives; when the thread is open, the next one in the list opens instead. */
export async function archive(c: Target, items: { id: string }[]): Promise<void> {
	if (c.state === 'archived') return;
	const next = neighbourId(items, c.id);
	const hadFocus = document.activeElement?.closest('li')?.contains(rowOf(c.id)) ?? false;
	if (!(await changeState(c, 'archived'))) return;
	if (page.params.id === c.id) {
		await goto(next ? threadHref(next) : listHref(), { noScroll: true });
		await refreshInbox();
	} else if (hadFocus && next) {
		// The focused row is gone; the keyboard goes on from the next one.
		rowOf(next)?.focus();
	}
}

/** Marks the latest answer unread; an open thread is left, or it would be read again. */
export async function putBackUnread(c: Target): Promise<void> {
	if (!c.lastInboundAt) {
		toast('Ta osoba jeszcze nie odpisała, więc nie ma czego oznaczyć.', 'info');
		return;
	}
	try {
		if (page.params.id === c.id) await goto(listHref(), { noScroll: true });
		await markUnread(c.id);
		await refreshInbox();
		toast(`${personText(c)}: oznaczono jako nieprzeczytane.`);
	} catch {
		toast('Nie udało się oznaczyć rozmowy.', 'error');
	}
}

/** The link of a conversation in the list. */
export function rowOf(id: string): HTMLElement | null {
	return document.getElementById(`rozmowa-${id}`);
}
