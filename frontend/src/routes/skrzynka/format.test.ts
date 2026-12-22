import { describe, expect, it } from 'vitest';
import type { ConversationSummary } from '$lib/api/conversations';
import {
	defaultReplyChannel,
	deliveryText,
	hasQuote,
	keepOpen,
	listFilter,
	neighbourId,
	personText,
	previewText,
	replyChannels,
	shortDateText,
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

describe('shortDateText', () => {
	const now = new Date('2026-12-22T09:00:00Z'); // 10:00 in Warsaw

	it.each([
		['2026-12-22T07:05:00Z', '08:05'],
		['2026-12-21T23:30:00Z', '00:30'], // already the 22nd in Warsaw
		['2026-12-21T22:59:00Z', 'wczoraj'],
		['2026-12-20T10:00:00Z', '20 gru'],
		['2025-12-22T09:00:00Z', '22 gru 2025']
	])('%s is %s', (iso, want) => {
		expect(shortDateText(iso, now)).toBe(want);
	});

	it('knows yesterday across a clock change', () => {
		// 25 October 2026 lasts 25 hours in Warsaw.
		expect(shortDateText('2026-10-24T22:10:00Z', new Date('2026-10-26T22:00:00Z'))).toBe('wczoraj');
	});
});

describe('neighbourId', () => {
	const items = [{ id: 'a' }, { id: 'b' }, { id: 'c' }];

	it('takes the next one, then the previous one', () => {
		expect(neighbourId(items, 'a')).toBe('b');
		expect(neighbourId(items, 'c')).toBe('b');
	});

	it('has none for the only one or one that is not listed', () => {
		expect(neighbourId([{ id: 'a' }], 'a')).toBeNull();
		expect(neighbourId(items, 'x')).toBeNull();
	});
});

describe('listFilter', () => {
	it('turns the address into a query', () => {
		expect(
			listFilter({
				view: 'wszystkie',
				state: 'archiwum',
				unread: true,
				q: '',
				page: 3,
				pageSize: 50
			})
		).toEqual({
			owner: 'all',
			state: 'archived',
			unread: true,
			q: undefined,
			limit: 50,
			offset: 100
		});
	});
});

describe('keepOpen', () => {
	const [a, b, c] = ['a', 'b', 'c'].map((id) => conv({ id })) as [
		ConversationSummary,
		ConversationSummary,
		ConversationSummary
	];

	it('leaves the open conversation where it was, now read', () => {
		expect(keepOpen([a, b, c], [a, c], 'b')).toEqual([a, { ...b, unread: false }, c]);
		expect(keepOpen([a, b, c], [], 'c')).toEqual([{ ...c, unread: false }]);
	});

	it('changes nothing when it is listed, or none is open', () => {
		expect(keepOpen([a, b], [b, a], 'a')).toEqual([b, a]);
		expect(keepOpen([a, b], [b], null)).toEqual([b]);
		expect(keepOpen([a], [b], 'x')).toEqual([b]);
	});
});
