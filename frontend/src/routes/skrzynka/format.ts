// Polish texts and URL parameters of the inbox. Everything shown comes from
// the backend (GET /conversations, GET /conversations/{id}).
import type {
	ConversationFilter,
	ConversationState,
	ConversationSummary,
	MessageDelivery,
	ThreadMessage
} from '$lib/api/conversations';
import type { Channel } from '$lib/api/recipients';

export { dateTimeText, pageParam } from '$lib/format/text';

export type ListParams = {
	view: View;
	state?: StateParam;
	unread: boolean;
	q: string;
	page: number;
	pageSize: number;
};

/** What the address of the list asks the backend for. */
export function listFilter(p: ListParams): ConversationFilter {
	return {
		owner: views[p.view],
		state: p.state ? states[p.state] : undefined,
		unread: p.unread,
		q: p.q || undefined,
		limit: p.pageSize,
		offset: (p.page - 1) * p.pageSize
	};
}

/**
 * The refreshed list, with the open conversation left where it was. Among the
 * unread ones it would vanish the moment it is opened, and "next" with it.
 */
export function keepOpen(
	before: ConversationSummary[],
	after: ConversationSummary[],
	openId: string | null
): ConversationSummary[] {
	const at = before.findIndex((c) => c.id === openId);
	const open = before[at];
	if (!open || after.some((c) => c.id === openId)) return after;
	return after.toSpliced(Math.min(at, after.length), 0, { ...open, unread: false });
}

/** ?widok= values, administrators only; everyone else sees their own threads. */
export const views = {
	moje: 'me',
	nieprzypisane: 'unassigned',
	wszystkie: 'all'
} as const satisfies Record<string, NonNullable<ConversationFilter['owner']>>;

export type View = keyof typeof views;

export function viewParam(raw: string | null, isAdmin: boolean): View {
	if (!isAdmin || raw === null || !(raw in views)) return 'moje';
	return raw as View;
}

/** ?stan= values; none means open and closed. */
export const states = {
	otwarte: 'open',
	zamkniete: 'closed',
	archiwum: 'archived'
} as const satisfies Record<string, ConversationState>;

export type StateParam = keyof typeof states;

export function stateParam(raw: string | null): StateParam | undefined {
	return raw !== null && raw in states ? (raw as StateParam) : undefined;
}

export const stateLabels: Record<ConversationState, string> = {
	open: 'Otwarta',
	closed: 'Zamknięta',
	archived: 'W archiwum'
};

export const channelLabels: Record<Channel, string> = { email: 'e-mail', sms: 'SMS' };

/** Who the thread is with; an unknown sender has no name. */
export function personText(
	c: Pick<ConversationSummary, 'recipientName' | 'unknownAddress'>
): string {
	if (c.recipientName.trim()) return c.recipientName;
	if (c.unknownAddress) return `Nieznany nadawca (${c.unknownAddress})`;
	return 'Nieznany nadawca';
}

/** The last message in one line, marked when it was ours. */
export function previewText(c: Pick<ConversationSummary, 'lastPreview' | 'lastDirection'>): string {
	const text = c.lastPreview.replace(/\s+/g, ' ').trim();
	if (!text) return '—';
	return c.lastDirection === 'out' ? `Ty: ${text}` : text;
}

/** What the reader sees of a message: an answer without the quote below it. */
export function shownBody(m: Pick<ThreadMessage, 'body' | 'bodyStripped' | 'redacted'>): string {
	if (m.redacted) return '';
	return m.bodyStripped?.trim() ? m.bodyStripped : m.body;
}

/** Whether "show the whole message" makes sense: the quote was cut off. */
export function hasQuote(m: Pick<ThreadMessage, 'body' | 'bodyStripped'>): boolean {
	return !!m.bodyStripped?.trim() && m.bodyStripped.trim() !== m.body.trim();
}

const deliveryLabels: Record<MessageDelivery['status'], string> = {
	queued: 'czeka',
	sending: 'wysyłanie',
	sent: 'wysłano',
	delivered: 'doręczono',
	failed: 'błąd',
	unknown: 'niepewne'
};

export function deliveryText(d: MessageDelivery): string {
	const label = deliveryLabels[d.status];
	return d.simulated && (d.status === 'sent' || d.status === 'delivered')
		? `${label} (symulacja)`
		: label;
}

/** Channels a reply can go by, with the reason when one cannot. */
export function replyChannels(c: ConversationSummary): { channel: Channel; why: string | null }[] {
	return [
		{
			channel: 'email',
			why: c.emailOptedOut ? 'zrezygnował(a) z e-maili' : c.canEmail ? null : 'brak adresu e-mail'
		},
		{
			channel: 'sms',
			why: c.smsOptedOut ? 'wypisał(a) się z SMS-ów' : c.canSms ? null : 'brak numeru telefonu'
		}
	];
}

/** The channel a reply goes by when the user does not pick one. */
export function defaultReplyChannel(c: ConversationSummary): Channel | null {
	const usable = replyChannels(c)
		.filter((o) => o.why === null)
		.map((o) => o.channel);
	if (c.lastInboundChannel && usable.includes(c.lastInboundChannel)) return c.lastInboundChannel;
	return usable[0] ?? null;
}

const warsaw = (options: Intl.DateTimeFormatOptions, locale = 'pl-PL') =>
	new Intl.DateTimeFormat(locale, { ...options, timeZone: 'Europe/Warsaw' });
const time = warsaw({ timeStyle: 'short' });
const dayMonth = warsaw({ day: 'numeric', month: 'short' });
const dayMonthYear = warsaw({ day: 'numeric', month: 'short', year: 'numeric' });
const isoDay = warsaw({ dateStyle: 'short' }, 'sv-SE');

/** A date as short as a list allows: "14:32", "wczoraj", "3 gru", "3 gru 2025". */
export function shortDateText(iso: string, now: Date = new Date()): string {
	const at = new Date(iso);
	const day = isoDay.format(at);
	const today = isoDay.format(now);
	if (day === today) return time.format(at);
	// Compared as calendar days: a day is not always 24 hours long.
	if (Date.parse(today) - Date.parse(day) === 86_400_000) return 'wczoraj';
	return (day.slice(0, 4) === today.slice(0, 4) ? dayMonth : dayMonthYear).format(at);
}

/** The conversation to open once `id` leaves the list: the one below, else above. */
export function neighbourId(items: { id: string }[], id: string): string | null {
	const i = items.findIndex((c) => c.id === id);
	if (i === -1) return null;
	return (items[i + 1] ?? items[i - 1])?.id ?? null;
}
