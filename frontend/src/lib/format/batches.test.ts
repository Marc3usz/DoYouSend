import { describe, expect, it } from 'vitest';
import { batchModeText, batchTitle, channelModeOf, targetChannels, usesChannel } from './batches';

describe('channelModeOf', () => {
	it.each([
		[undefined, 'both'],
		[null, 'both'],
		[[], 'both'],
		[['email', 'sms'], 'both'],
		[['sms', 'email'], 'both'],
		[['email'], 'email'],
		[['sms'], 'sms']
	] as const)('%j -> %s', (channels, want) => {
		expect(channelModeOf(channels)).toBe(want);
	});
});

describe('usesChannel', () => {
	it('treats a batch without recorded channels as sent on both', () => {
		expect(usesChannel(undefined, 'email')).toBe(true);
		expect(usesChannel(undefined, 'sms')).toBe(true);
	});
	it('knows the channel a single-channel batch skipped', () => {
		expect(usesChannel(['sms'], 'email')).toBe(false);
		expect(usesChannel(['sms'], 'sms')).toBe(true);
		expect(usesChannel(['email'], 'sms')).toBe(false);
	});
});

describe('batchTitle', () => {
	it('uses the subject when there is one', () => {
		expect(batchTitle({ subject: ' Zebranie ', body: 'Treść' })).toBe('Zebranie');
	});
	it('falls back to the start of the body for an SMS without a subject', () => {
		expect(batchTitle({ subject: '', body: 'Zebranie\nodbędzie się jutro.' })).toBe(
			'SMS: Zebranie odbędzie się jutro.'
		);
	});
	it('cuts a long body', () => {
		const title = batchTitle({ subject: '  ', body: 'a'.repeat(200) });
		expect(title).toBe(`SMS: ${'a'.repeat(60)}…`);
	});
	it('has a placeholder when the list row carries no body', () => {
		expect(batchTitle({ subject: '' })).toBe('(SMS bez tematu)');
	});
});

describe('targetChannels', () => {
	const both = ['email', 'sms'] as const;
	it.each([
		['fixed mode ignores the preference', 'sms', both, ['email'], false, ['email']],
		['preference kept', 'email', both, both, true, ['email']],
		['preferred missing, other works', 'email', ['sms'], both, true, ['sms']],
		['nothing works stays on the preference', 'sms', [], both, true, ['sms']],
		['no preference takes the backup route', null, both, ['sms'], true, ['sms']],
		['empty backup route means both', null, both, [], true, ['email', 'sms']]
	] as const)('%s', (_, pref, working, fallback, respect, want) => {
		expect(targetChannels(pref, working, fallback, respect)).toEqual(want);
	});
});

describe('batchModeText', () => {
	it('names the backup route of a batch sent by preference', () => {
		expect(batchModeText({ channels: ['email'], respectPreferences: true })).toBe(
			'Wedle preferencji (pozostali: tylko e-mail)'
		);
		expect(batchModeText({ channels: ['email', 'sms'] })).toBe('E-mail i SMS');
		expect(batchModeText({ channels: ['email', 'sms'], respectPreferences: true })).toBe(
			'Wedle preferencji (pozostali: e-mail i SMS)'
		);
	});
	it('counts every channel as used when preferences were followed', () => {
		expect(usesChannel(['email'], 'sms', true)).toBe(true);
	});
});
