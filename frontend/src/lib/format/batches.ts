// Polish texts about a batch shared by the composer and the history pages.
import type { Channel } from '$lib/api/recipients';

export type ChannelMode = 'both' | 'email' | 'sms';

/**
 * The channel choice of a batch. A batch recorded before the channels were
 * stored has none listed and went out on both.
 */
export function channelModeOf(channels: readonly Channel[] | undefined | null): ChannelMode {
	if (!channels || channels.length === 0) return 'both';
	const email = channels.includes('email');
	const sms = channels.includes('sms');
	if (email && !sms) return 'email';
	if (sms && !email) return 'sms';
	return 'both';
}

export const channelModeLabels: Record<ChannelMode, string> = {
	both: 'E-mail i SMS',
	email: 'Tylko e-mail',
	sms: 'Tylko SMS'
};

/** The channel choice inside a sentence: "pozostali: tylko e-mail", "e-mail i SMS". */
export const channelModeInline: Record<ChannelMode, string> = {
	both: 'e-mail i SMS',
	email: 'tylko e-mail',
	sms: 'tylko SMS'
};

/**
 * What the channel choice of a batch was, for the history. A batch sent
 * according to preferences names its backup route too.
 */
export function batchModeText(batch: {
	channels?: readonly Channel[] | null;
	respectPreferences?: boolean;
}): string {
	const mode = channelModeOf(batch.channels);
	return batch.respectPreferences
		? `Wedle preferencji (pozostali: ${channelModeInline[mode]})`
		: channelModeLabels[mode];
}

/**
 * The channels meant for one recipient, before checking which work. Mirrors
 * recipients.TargetChannels in the backend, which decides for real; the
 * composer uses it only to list people whose data is missing.
 *
 * Without respectPreferences everyone gets fallback. With it, someone who
 * prefers a channel gets only that one, or the other one when theirs does not
 * work; people without a preference get fallback (the backup route).
 */
export function targetChannels(
	preference: Channel | null | undefined,
	working: readonly Channel[],
	fallback: readonly Channel[],
	respectPreferences: boolean
): Channel[] {
	const backup: Channel[] = (['email', 'sms'] as const).filter(
		(c) => fallback.length === 0 || fallback.includes(c)
	);
	if (!respectPreferences || !preference) return backup;
	if (working.includes(preference)) return [preference];
	const other: Channel = preference === 'email' ? 'sms' : 'email';
	return working.includes(other) ? [other] : [preference];
}

/** Whether a batch used the channel at all. */
export function usesChannel(
	channels: readonly Channel[] | undefined | null,
	channel: Channel,
	respectPreferences = false
): boolean {
	// Following preferences, anyone may have got either channel.
	if (respectPreferences) return true;
	const mode = channelModeOf(channels);
	return mode === 'both' || mode === channel;
}

/** How many characters of the body stand in for a missing subject. */
const TITLE_BODY_CHARS = 60;

/**
 * What to call a batch on screen. An SMS-only batch may have no subject, so
 * the start of its body is shown instead; the body itself is never changed.
 */
export function batchTitle(batch: { subject: string; body?: string }): string {
	const subject = batch.subject.trim();
	if (subject !== '') return subject;
	const body = (batch.body ?? '').trim().replace(/\s+/g, ' ');
	if (body === '') return '(SMS bez tematu)';
	const cut = body.length > TITLE_BODY_CHARS ? `${body.slice(0, TITLE_BODY_CHARS)}…` : body;
	return `SMS: ${cut}`;
}
