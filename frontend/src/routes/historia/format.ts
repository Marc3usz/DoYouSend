// Polish texts for the batch history. Every number and status comes from the
// backend (GET /batches, GET /batches/{id}).
import type { Channel } from '$lib/api/recipients';
import type { BatchRecipient, BatchStatus, Delivery, DeliveryStatus } from '$lib/api/batches';
import { plural } from '$lib/format/text';

export { dateTimeText, pageParam } from '$lib/format/text';

export const batchStatusLabels: Record<BatchStatus, string> = {
	draft: 'Szkic',
	scheduled: 'Zaplanowana',
	running: 'W trakcie',
	done: 'Wysłano',
	done_with_errors: 'Wysłano z błędami',
	cancelled: 'Anulowana'
};

export const deliveryStatusLabels: Record<DeliveryStatus, string> = {
	pending: 'Czeka',
	sending: 'Wysyłanie',
	sent: 'Wysłano',
	delivered: 'Doręczono',
	failed: 'Błąd'
};

/** Statuses the history can be filtered by: the ones the API actually sets. */
export const filterStatuses: BatchStatus[] = ['running', 'done', 'done_with_errors'];

/**
 * Why nobody could be reached. The backend marks a recipient unreachable when none of the
 * batch's own channels has a contact, so an SMS-only batch means "no phone" even if the
 * person has an e-mail.
 */
export function unreachableText(usesEmail: boolean, usesSms: boolean): string {
	if (usesEmail && !usesSms) return 'brak e-maila';
	if (usesSms && !usesEmail) return 'brak telefonu';
	return 'brak e-maila i telefonu';
}

/** Formats count of excluded recipients: 1 wykluczona osoba, 2 wykluczone osoby, 5 wykluczonych osób. */
export function excludedText(n: number): string {
	return `${n} ${plural(n, 'wykluczona osoba', 'wykluczone osoby', 'wykluczonych osób')}`;
}

export function isBatchStatus(value: string | null): value is BatchStatus {
	return value !== null && Object.hasOwn(batchStatusLabels, value);
}

/** The delivery of one channel, or undefined when the batch did not use it for the person. */
export function deliveryOf(r: BatchRecipient, channel: Channel): Delivery | undefined {
	return r.deliveries.find((d) => d.channel === channel);
}

/** Formats retry attempts count in Polish (e.g. "2 próby", "5 prób"). */
export const attemptsText = (n: number) => `${n} ${plural(n, 'próba', 'próby', 'prób')}`;

/**
 * One table cell: the status, the SMS parts, retry attempts and the classified
 * reason of a failure. Without a delivery, `used` tells a channel the batch
 * skipped on purpose ("nie dotyczy") from a person missing that contact.
 */
export function deliveryText(d: Delivery | undefined, used = true): string {
	if (!d) return used ? 'brak kontaktu' : 'nie dotyczy';
	const label = deliveryStatusLabels[d.status];
	const details: string[] = [];
	if (d.channel === 'sms' && d.parts > 1) {
		details.push(`${d.parts} części`);
	}
	if (d.attempts > 1) {
		details.push(attemptsText(d.attempts));
	}
	const meta = details.length > 0 ? ` (${details.join(', ')})` : '';
	const reason = d.status === 'failed' && d.error ? `: ${failureReasonText(d.error)}` : '';
	return `${label}${meta}${reason}`;
}

/**
 * The Polish text of a stored failure reason. The backend stores short English
 * reasons (delivery.describe, delivery reports); the known ones read as Polish,
 * anything else is a generic "błąd operatora" — the raw text goes to a tooltip
 * (see rawFailureReason), not into the Polish sentence.
 */
export function failureReasonText(reason: string): string {
	const r = reason.toLowerCase();
	const known: [boolean, string][] = [
		[r.startsWith('render body'), 'brak danych do pola w treści (np. imienia)'],
		[r.startsWith('sms over the part limit'), 'SMS dłuższy niż limit części z ustawień'],
		[r.includes('interrupted while sending'), 'wysyłkę przerwał restart serwera — wynik nieznany'],
		[
			r.includes('report expired') || r.includes('no delivery report'),
			'operator nie ma raportu doręczenia — wynik nieznany'
		],
		[r.startsWith('unclassified'), 'nieznany wynik — wiadomość mogła dotrzeć'],
		[r.includes('invalid recipient'), 'nieprawidłowy adres lub numer'],
		[
			r.includes('credentials rejected'),
			'operator odrzucił klucz API lub login — popraw ustawienia wysyłki i wyślij ponownie'
		],
		[
			r.includes('sender not verified'),
			'operator nie przyjmuje adresu nadawcy — zweryfikuj go i wyślij ponownie'
		],
		[
			r.includes('number skipped by the gateway'),
			'bramka pominęła ten numer (nieprawidłowy albo na jej czarnej liście)'
		],
		[r.includes('recipient opted out'), 'odbiorca zrezygnował z tego kanału'],
		[
			r.includes('discarded by an administrator'),
			'administrator odrzucił wiadomości czekające na wstrzymanym kanale'
		],
		[r.includes('rate limit'), 'operator chwilowo ograniczył wysyłkę'],
		[r.includes('no sender configured'), 'brak skonfigurowanego operatora'],
		[
			r.includes('timeout') || r.includes('timed out') || r.includes('deadline'),
			'operator nie odpowiedział na czas'
		],
		[r.includes('unavailable'), 'operator był niedostępny'],
		[r.startsWith('transient'), 'chwilowy błąd operatora'],
		[r.startsWith('permanent'), 'operator odrzucił wiadomość'],
		[r === 'delivery failed', 'nie doręczono']
	];
	const hit = known.find(([match]) => match);
	return hit ? hit[1] : 'błąd operatora';
}

/** The operator's own words for a failed delivery, shown as a tooltip; undefined otherwise. */
export function rawFailureReason(d: Delivery | undefined): string | undefined {
	return d?.status === 'failed' && d.error ? d.error : undefined;
}

/** Whether a history page should keep refreshing: something is still being sent. */
export function stillSending(status: BatchStatus): boolean {
	return status === 'running';
}

/** How long after a batch finished the page keeps waiting for delivery reports. */
export const REPORT_WAIT_MS = 10 * 60 * 1000;

/**
 * How often the detail page should reload, or null to stop: fast while sending, slower
 * while a recently finished batch still has deliveries waiting for an operator's report
 * (sent → delivered/failed arrives later through the webhooks).
 */
export function refreshEveryMs(
	batch: { status: BatchStatus; finishedAt: string | null; recipients?: BatchRecipient[] },
	now: number
): number | null {
	if (stillSending(batch.status)) return 3000;
	if (!batch.finishedAt) return null;
	if (now - Date.parse(batch.finishedAt) > REPORT_WAIT_MS) return null;
	const waiting = (batch.recipients ?? []).some((r) =>
		r.deliveries.some((d) => d.status === 'sent')
	);
	return waiting ? 15000 : null;
}

/** "1 raz", "2 razy", "5 razy": how many times a batch was retried. */
export const timesText = (n: number) => `${n} ${n === 1 ? 'raz' : 'razy'}`;

/** The e-mail From as shown in history: "Name <address>", or a dash for old batches. */
export function fromText(from: { email: string; name: string } | null | undefined): string {
	if (!from) return '—';
	return from.name ? `${from.name} <${from.email}>` : from.email;
}
