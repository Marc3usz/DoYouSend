import { describe, expect, it } from 'vitest';
import type { ConversationSummary } from '$lib/api/conversations';
import {
	defaultReplyChannel,
	deliveryText,
	hasQuote,
	personText,
	previewText,
	replyChannels,
	shownBody,
	stateParam,
	viewParam
} from './format';

const conv = (over: Partial<ConversationSummary> = {}): ConversationSummary => ({
	id: '00000000-0000-4000-8000-000000000001',
	recipientId: '00000000-0000-4000-8000-000000000002',
	recipientName: 'Jan Kowalski',
	state: 'open',
	autoAssigned: false,
	lastMessageAt: '2026-12-18T10:00:00Z',
	lastInboundAt: '2026-12-18T10:00:00Z',
	lastPreview: 'Będę na zebraniu.',
	lastDirection: 'in',
	unread: true,
	canEmail: true,
	canSms: true,
	emailOptedOut: false,
	smsOptedOut: false,
	...over
});

describe('URL parameters', () => {
	it('lets only administrators pick another view', () => {
		expect(viewParam('wszystkie', true)).toBe('wszystkie');
		expect(viewParam('wszystkie', false)).toBe('moje');
		expect(viewParam('cokolwiek', true)).toBe('moje');
		expect(viewParam(null, true)).toBe('moje');
	});
	it('accepts only known states', () => {
		expect(stateParam('archiwum')).toBe('archiwum');
		expect(stateParam('open')).toBeUndefined();
		expect(stateParam(null)).toBeUndefined();
	});
});

describe('texts', () => {
	it('names an unknown sender', () => {
		expect(personText(conv())).toBe('Jan Kowalski');
		expect(personText(conv({ recipientName: '', unknownAddress: '+48500100177' }))).toBe(
			'Nieznany nadawca (+48500100177)'
		);
		expect(personText(conv({ recipientName: '' }))).toBe('Nieznany nadawca');
	});
	it('marks our own last message and keeps it on one line', () => {
		expect(
			previewText(conv({ lastPreview: 'Dzień dobry,\n\nzapraszamy', lastDirection: 'out' }))
		).toBe('Ty: Dzień dobry, zapraszamy');
		expect(previewText(conv({ lastPreview: '   ' }))).toBe('—');
	});
	it('says when a send was only simulated', () => {
		expect(deliveryText({ channel: 'sms', status: 'sent', simulated: true })).toBe(
			'wysłano (symulacja)'
		);
		expect(deliveryText({ channel: 'email', status: 'unknown' })).toBe('niepewne');
	});
});

describe('quotes', () => {
	const m = { body: 'Dziękuję.\n\n> Zebranie w piątek.', bodyStripped: 'Dziękuję.' };
	it('shows an answer without the quote, and offers the whole message', () => {
		expect(shownBody(m)).toBe('Dziękuję.');
		expect(hasQuote(m)).toBe(true);
	});
	it('falls back to the body when nothing was stripped', () => {
		expect(shownBody({ body: 'Tak', bodyStripped: '' })).toBe('Tak');
		expect(hasQuote({ body: 'Tak', bodyStripped: 'Tak' })).toBe(false);
		expect(shownBody({ body: 'x', redacted: true })).toBe('');
	});
});

describe('reply channel', () => {
	it('answers by the channel the person wrote on', () => {
		expect(defaultReplyChannel(conv({ lastInboundChannel: 'sms' }))).toBe('sms');
		expect(defaultReplyChannel(conv({ lastInboundChannel: 'email' }))).toBe('email');
	});
	it('skips a channel the person opted out of or has no contact for', () => {
		expect(defaultReplyChannel(conv({ lastInboundChannel: 'sms', smsOptedOut: true }))).toBe(
			'email'
		);
		expect(defaultReplyChannel(conv({ canEmail: false, canSms: false }))).toBeNull();
		expect(replyChannels(conv({ smsOptedOut: true }))[1]?.why).toBe('wypisał(a) się z SMS-ów');
	});
});
