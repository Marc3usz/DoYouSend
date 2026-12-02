// Endpoints of the messaging domain (domain B, MichalK252), see docs/api/openapi.yaml.
import { api } from './client';
import type { RecipientSelection } from './groups';

export type MessageDraft = {
	/** E-mail subject only. */
	subject: string;
	/** One body for both channels, sent byte for byte: never trim or reformat it. */
	body: string;
	/** Target channels: ['email', 'sms'] (default), ['email'], or ['sms']. */
	channels?: ('email' | 'sms')[];
	/** Everyone with a contact preference gets that channel; channels are the backup route. */
	respectPreferences?: boolean;
	selection?: RecipientSelection;
};

export type SmsLength = {
	encoding: 'GSM7' | 'UCS2';
	units: number;
	parts: number;
};

export type SendEstimate = {
	template: SmsLength;
	placeholders: string[];
	unknownPlaceholders: string[];
	recipientCount: number;
	emailCount: number;
	smsCount: number;
	partialCount: number;
	unreachableCount: number;
	ucs2Count: number;
	minPartsPerRecipient: number;
	maxPartsPerRecipient: number;
	totalSmsParts: number;
	/** Thousandths of a złoty: 1000 = 1 zł. */
	costMilli: number;
	renderFailedIds: string[];
	sampleBody?: string;
	sampleRecipientName?: string;
	/** Most parts one SMS may have (settings: sms_max_parts); 0 or absent = no limit. */
	smsPartLimit?: number;
};

/** Pre-send summary of a draft: POST /messages/preview. */
export function previewMessage(
	draft: MessageDraft,
	fetch?: typeof globalThis.fetch
): Promise<SendEstimate> {
	return api<SendEstimate>('/messages/preview', { method: 'POST', body: draft, fetch });
}
