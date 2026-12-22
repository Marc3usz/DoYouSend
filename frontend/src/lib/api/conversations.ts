// Two-way communication: conversations, replies and what providers send us.
// Contract: docs/api/openapi.yaml (conversations, admin inbound events).
import { api } from './client';
import type { Channel } from './recipients';

export type ConversationState = 'open' | 'closed' | 'archived';

export type ConversationSummary = {
	id: string;
	/** Absent when the person was deleted or the sender is unknown. */
	recipientId?: string;
	recipientName: string;
	recipientType?: string;
	/** Absent: the administrators' queue. */
	ownerId?: string;
	ownerName?: string;
	state: ConversationState;
	/** An unknown sender's address or number; administrators only. */
	unknownAddress?: string;
	/** Assigned by a rule (the last sender to the number), worth a look. */
	autoAssigned: boolean;
	lastMessageAt: string;
	lastInboundAt: string | null;
	lastPreview: string;
	lastDirection: 'in' | 'out' | '';
	unread: boolean;
	canEmail: boolean;
	canSms: boolean;
	emailOptedOut: boolean;
	smsOptedOut: boolean;
	/** The channel of the latest answer: the default for a reply. */
	lastInboundChannel?: Channel;
};

export type ConversationPage = { items: ConversationSummary[]; total: number };

export type MessageDelivery = {
	channel: Channel;
	status: 'queued' | 'sending' | 'sent' | 'delivered' | 'failed' | 'unknown';
	error?: string;
	simulated?: boolean;
};

export type ThreadMessage = {
	id: string;
	direction: 'in' | 'out';
	kind: 'campaign' | 'reply' | 'inbound';
	campaignId?: string;
	authorId?: string;
	authorName?: string;
	channel?: Channel;
	subject?: string;
	/** Exactly as received or sent; never reformat it. */
	body: string;
	/** An e-mail answer without the quoted message below it. */
	bodyStripped?: string;
	attachments?: { name: string; type: string; size: number }[];
	deliveries?: MessageDelivery[];
	createdAt: string;
	/** The text was removed by the retention policy. */
	redacted?: boolean;
};

export type Thread = ConversationSummary & { messages: ThreadMessage[] };

export type ConversationFilter = {
	/** me (default), unassigned or all; the last two for administrators. */
	owner?: 'me' | 'unassigned' | 'all';
	state?: ConversationState;
	unread?: boolean;
	/** Also conversations nobody answered yet. */
	quiet?: boolean;
	q?: string;
	limit?: number;
	offset?: number;
};

export function listConversations(
	filter: ConversationFilter = {},
	fetch?: typeof globalThis.fetch
): Promise<ConversationPage> {
	const q = new URLSearchParams();
	if (filter.owner) q.set('owner', filter.owner);
	if (filter.state) q.set('state', filter.state);
	if (filter.unread) q.set('unread', 'true');
	if (filter.quiet) q.set('quiet', 'true');
	if (filter.q) q.set('q', filter.q);
	if (filter.limit) q.set('limit', String(filter.limit));
	if (filter.offset) q.set('offset', String(filter.offset));
	return api<ConversationPage>(`/conversations${q.size > 0 ? `?${q}` : ''}`, { fetch });
}

export async function unreadCount(fetch?: typeof globalThis.fetch): Promise<number> {
	const { count } = await api<{ count: number }>('/conversations/unread-count', { fetch });
	return count;
}

/** What the composer shows about answers (GET /conversations/settings). */
export type ReplySettings = {
	allowRepliesDefault: boolean;
	/** E-mail answers reach the app (an inbound domain is set up). */
	emailReplies: boolean;
	/** SMS go from a 2WAY number, so SMS answers reach the app. */
	smsReplies: boolean;
};

export function replySettings(fetch?: typeof globalThis.fetch): Promise<ReplySettings> {
	return api<ReplySettings>('/conversations/settings', { fetch });
}

export function getThread(id: string, fetch?: typeof globalThis.fetch): Promise<Thread> {
	return api<Thread>(`/conversations/${encodeURIComponent(id)}`, { fetch });
}

export function markRead(id: string, fetch?: typeof globalThis.fetch): Promise<void> {
	return api<void>(`/conversations/${encodeURIComponent(id)}/read`, { method: 'POST', fetch });
}

/** Puts the latest answer back among the unread ones, for this user only. */
export function markUnread(id: string, fetch?: typeof globalThis.fetch): Promise<void> {
	return api<void>(`/conversations/${encodeURIComponent(id)}/read`, { method: 'DELETE', fetch });
}

export type ReplyRequest = {
	body: string;
	/** E-mail only; empty: "Re: <subject of the campaign>". */
	subject?: string;
	/** Empty: the channel of the latest answer. */
	channels?: Channel[];
};

/** Sends a 1:1 reply. Reuse the key when repeating the same reply after an error. */
export function sendReply(
	id: string,
	reply: ReplyRequest,
	idempotencyKey: string,
	fetch?: typeof globalThis.fetch
): Promise<ThreadMessage> {
	return api<ThreadMessage>(`/conversations/${encodeURIComponent(id)}/messages`, {
		method: 'POST',
		body: reply,
		headers: { 'Idempotency-Key': idempotencyKey },
		fetch
	});
}

export type ConversationUpdate = {
	state?: ConversationState;
	/** Administrators only; "" leaves the conversation unassigned. */
	ownerId?: string;
};

export function updateConversation(
	id: string,
	change: ConversationUpdate,
	fetch?: typeof globalThis.fetch
): Promise<ConversationSummary> {
	return api<ConversationSummary>(`/conversations/${encodeURIComponent(id)}`, {
		method: 'PATCH',
		body: change,
		fetch
	});
}

/** Records or lifts an opt-out (administrators). */
export function setOptOut(
	recipientId: string,
	channel: Channel,
	optedOut: boolean,
	fetch?: typeof globalThis.fetch
): Promise<void> {
	return api<void>(`/recipients/${encodeURIComponent(recipientId)}/opt-out`, {
		method: 'PATCH',
		body: { channel, optedOut },
		fetch
	});
}

export type SimulatedAnswer = {
	/** Answer as this conversation's recipient: from and to are filled in by the backend. */
	conversationId?: string;
	channel: Channel;
	/** A phone number or an e-mail address; not needed with conversationId. */
	from?: string;
	/** Our 2WAY number, or the reply address r+<token>@... */
	to?: string;
	subject?: string;
	text: string;
};

/** Stores a made-up answer as if a provider sent it (DRY_RUN only, administrators). */
export function simulateAnswer(
	answer: SimulatedAnswer,
	fetch?: typeof globalThis.fetch
): Promise<{ eventId: number }> {
	return api<{ eventId: number }>('/admin/simulate/inbound', {
		method: 'POST',
		body: answer,
		fetch
	});
}

export type InboundEventState = 'pending' | 'retry' | 'done' | 'dead';

export type InboundEvent = {
	id: number;
	provider: string;
	kind: 'status' | 'inbound_sms' | 'inbound_email';
	receivedAt: string;
	payloadSize: number;
	state: InboundEventState;
	attempts: number;
	lastError?: string;
	resultRef?: string;
	processedAt: string | null;
};

export type InboundEventPage = {
	items: InboundEvent[];
	total: number;
	retryCount: number;
	deadCount: number;
};

export function listInboundEvents(
	filter: { state?: InboundEventState; limit?: number; offset?: number } = {},
	fetch?: typeof globalThis.fetch
): Promise<InboundEventPage> {
	const q = new URLSearchParams();
	if (filter.state) q.set('state', filter.state);
	if (filter.limit) q.set('limit', String(filter.limit));
	if (filter.offset) q.set('offset', String(filter.offset));
	return api<InboundEventPage>(`/admin/inbound-events${q.size > 0 ? `?${q}` : ''}`, { fetch });
}

export function reprocessInboundEvent(id: number, fetch?: typeof globalThis.fetch): Promise<void> {
	return api<void>(`/admin/inbound-events/${id}/reprocess`, { method: 'POST', fetch });
}

export type ChannelPause = {
	channel: Channel;
	provider: string;
	reasonCode: string;
	pausedAt: string;
};

export async function listChannelPauses(fetch?: typeof globalThis.fetch): Promise<ChannelPause[]> {
	const { items } = await api<{ items: ChannelPause[] }>('/admin/channel-pauses', { fetch });
	return items;
}

export function resumeChannel(channel: Channel, fetch?: typeof globalThis.fetch): Promise<void> {
	return api<void>(`/admin/channel-pauses/${channel}/resume`, { method: 'POST', fetch });
}

/** Fails what waits on a paused channel and lifts the pause; returns how many failed. */
export async function discardChannel(
	channel: Channel,
	fetch?: typeof globalThis.fetch
): Promise<number> {
	const { failed } = await api<{ failed: number }>(`/admin/channel-pauses/${channel}/discard`, {
		method: 'POST',
		fetch
	});
	return failed;
}
