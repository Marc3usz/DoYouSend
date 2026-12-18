// Batch endpoints of the delivery domain (domain B), see docs/api/openapi.yaml.
import { api } from './client';
import type { RecipientSelection } from './groups';
import type { Channel } from './recipients';

export type BatchStatus =
	'draft' | 'scheduled' | 'running' | 'done' | 'done_with_errors' | 'cancelled';

export type DeliveryStatus = 'pending' | 'sending' | 'sent' | 'delivered' | 'failed';

export type BatchRequest = {
	/** E-mail subject only. */
	subject: string;
	/** One body for both channels, sent byte for byte: never trim or reformat it. */
	body: string;
	/** Target channels: ['email', 'sms'] (default), ['email'], or ['sms']. */
	channels?: Channel[];
	/** Everyone with a contact preference gets that channel; channels are the backup route. */
	respectPreferences?: boolean;
	/** An id from GET /me/senders; omitted means that list's defaultId. */
	senderId?: string;
	/** Whether recipients may answer; omitted means the school's default. */
	allowReplies?: boolean;
	selection: RecipientSelection;
};

/** The e-mail From a batch actually used. */
export type BatchFrom = { email: string; name: string };

export type BatchSummary = {
	id: string;
	subject: string;
	status: BatchStatus;
	createdBy: { id: string; fullName: string };
	createdAt: string;
	finishedAt: string | null;
	groups: { id: string; name: string }[];
	recipientCount: number;
	partialCount: number;
	failedCount: number;
	totalSmsParts: number;
	/** Thousandths of a złoty: 1000 = 1 zł. */
	costMilli: number;
	/** Channels the batch was sent on; absent on older responses (= both). */
	channels?: Channel[];
	/** Sent according to contact preferences; channels were the backup route. */
	respectPreferences?: boolean;
	/** How many times "retry failed" was run. */
	retryCount?: number;
	lastRetryAt?: string | null;
	/** null for batches recorded before the sender was stored. */
	from?: BatchFrom | null;
	/** Recipients could answer; their answers are in the inbox. */
	allowReplies?: boolean;
	/** Answers received to this batch. */
	replyCount?: number;
};

export type BatchPage = { items: BatchSummary[]; total: number };

export type Delivery = {
	channel: Channel;
	status: DeliveryStatus;
	parts: number;
	/** Cumulative across retries. */
	attempts: number;
	error: string | null;
	updatedAt?: string;
	/** The message never left the server (DRY_RUN or the fake SMS gateway). */
	simulated?: boolean;
};

export type BatchRecipient = {
	recipientId: string;
	firstName: string;
	lastName: string;
	/** The body this person got, identical on both channels; null when it could not render. */
	renderedBody: string | null;
	partial: boolean;
	unreachable: boolean;
	deliveries: Delivery[];
};

export type BatchDetail = BatchSummary & {
	body: string;
	recipientIds: string[];
	excludedRecipientIds?: string[];
	recipients: BatchRecipient[];
	/** Failed deliveries a plain retry re-sends. */
	retryableCount?: number;
	/** Failed deliveries whose outcome is unknown: the gateway may have delivered them. */
	uncertainCount?: number;
};

/**
 * POST /batches: the sender's final confirmation. The same idempotencyKey for
 * the same draft makes a double click or a retried request return the same
 * batch instead of sending twice.
 */
export function sendBatch(
	request: BatchRequest,
	idempotencyKey: string,
	fetch?: typeof globalThis.fetch
): Promise<BatchDetail> {
	return api<BatchDetail>('/batches', {
		method: 'POST',
		body: request,
		headers: { 'Idempotency-Key': idempotencyKey },
		fetch
	});
}

export type BatchListQuery = { status?: BatchStatus; limit?: number; offset?: number };

/** GET /batches: history, newest first. Senders get their own batches only. */
export function listBatches(
	query: BatchListQuery,
	fetch?: typeof globalThis.fetch
): Promise<BatchPage> {
	const params = new URLSearchParams();
	for (const [key, value] of Object.entries(query)) {
		if (value !== undefined) params.set(key, String(value));
	}
	const search = params.size > 0 ? `?${params}` : '';
	return api<BatchPage>(`/batches${search}`, { fetch });
}

/** GET /batches/{id}: the status of both channels for every recipient. */
export function getBatch(id: string, fetch?: typeof globalThis.fetch): Promise<BatchDetail> {
	return api<BatchDetail>(`/batches/${encodeURIComponent(id)}`, { fetch });
}

/**
 * POST /batches/{id}/retry: re-sends failed deliveries. includeUncertain also
 * re-sends those the gateway may have delivered, so some people may get the
 * message twice.
 */
export function retryBatch(
	id: string,
	options: { includeUncertain?: boolean } = {},
	fetch?: typeof globalThis.fetch
): Promise<BatchDetail> {
	return api<BatchDetail>(`/batches/${encodeURIComponent(id)}/retry`, {
		method: 'POST',
		body: options.includeUncertain ? { includeUncertain: true } : undefined,
		fetch
	});
}
