import { describe, expect, it } from 'vitest';
import { ApiError } from '$lib/api/client';
import type { SettingItem, Settings } from '$lib/api/admin';
import {
	collectChanges,
	keptValues,
	layout,
	placedKeys,
	isLocalHost,
	sendsExternally,
	settingsFailureOf,
	testFailureOf,
	turnsRealSendingOn
} from './settings';

const item = (over: Partial<SettingItem>): SettingItem => ({
	key: 'sms_sender_name',
	group: 'sms',
	kind: 'text',
	value: 'SZKOLA-TEST',
	set: true,
	source: 'env',
	envVar: 'SMS_SENDER_NAME',
	unreadable: false,
	...over
});

const current: Settings = {
	dryRun: true,
	dryRunLocked: false,
	sendsExternally: false,
	items: [
		item({}),
		item({ key: 'sms_price_per_part_pln', kind: 'price', value: '0.08', source: 'panel' }),
		item({ key: 'smsplanet_api_token', kind: 'secret', value: null, set: true, source: 'panel' }),
		item({ key: 'sendgrid_api_key', kind: 'secret', value: null, set: false, source: 'default' }),
		item({ key: 'dry_run', group: 'general', kind: 'bool', value: 'true' })
	]
};

const form = (entries: Record<string, string>) => {
	const d = new FormData();
	for (const [k, v] of Object.entries(entries)) d.set(k, v);
	return d;
};

describe('collectChanges', () => {
	it('sends only what changed, so .env values are not copied into the panel', () => {
		const got = collectChanges(
			form({
				sms_sender_name: 'SZKOLA-TEST',
				sms_price_per_part_pln: ' 0.09 ',
				dry_run: 'true',
				smsplanet_api_token: '',
				sendgrid_api_key: ''
			}),
			current
		);
		expect(got).toEqual({ sms_price_per_part_pln: '0.09' });
	});
	it('sets a typed secret and resets panel values to null', () => {
		const got = collectChanges(
			form({
				sendgrid_api_key: ' SG.x ',
				'reset:smsplanet_api_token': 'on',
				'reset:sms_sender_name': 'on'
			}),
			current
		);
		// sms_sender_name comes from .env: there is nothing to reset.
		expect(got).toEqual({ sendgrid_api_key: 'SG.x', smsplanet_api_token: null });
	});
	it('drops an emptied address instead of sending an empty string', () => {
		const withReplyTo: Settings = {
			...current,
			items: [
				item({
					key: 'email_reply_to',
					group: 'email',
					kind: 'address',
					value: 'sekretariat@example.test',
					source: 'panel'
				})
			]
		};
		expect(collectChanges(form({ email_reply_to: '  ' }), withReplyTo)).toEqual({
			email_reply_to: null
		});
	});
	it('never keeps secrets to show them again', () => {
		expect(
			keptValues(form({ smsplanet_api_token: 'secret', sms_sender_name: 'A' }), current)
		).toEqual({
			sms_sender_name: 'A'
		});
	});
});

describe('settingsFailureOf', () => {
	const apiError = (status: number, body: object) => new ApiError(status, 'x', body);
	it('asks for confirmation of real sending', () => {
		const got = settingsFailureOf(apiError(409, { code: 'confirmation_required', message: 'x' }));
		expect(got.needsConfirmation).toBe(true);
		expect(got.failure).toMatch(/WYSYŁAJ/);
	});
	it('explains a configuration the operator cannot start with', () => {
		const got = settingsFailureOf(
			apiError(400, {
				code: 'invalid_input',
				message: 'x',
				fields: [
					{ field: 'config', message: 'SENDGRID_API_KEY is required' },
					{ field: 'sms_price_per_part_pln', message: 'x' }
				]
			})
		);
		expect(got.failure).toMatch(/SENDGRID_API_KEY is required/);
		expect(got.fields.sms_price_per_part_pln).toMatch(/0\.08/);
	});
	it('explains the server lock', () => {
		expect(
			settingsFailureOf(apiError(409, { code: 'dry_run_locked', message: 'x' })).failure
		).toMatch(/DRY_RUN_LOCK/);
	});
	it('asks to wait for a batch being sent', () => {
		const got = settingsFailureOf(apiError(409, { code: 'batches_running', message: 'x' }));
		expect(got.needsConfirmation).toBe(false);
		expect(got.failure).toMatch(/Trwa wysyłka/);
	});
});

describe('collectChanges with emptied fields', () => {
	it('drops the panel value of any emptied field instead of storing an empty string', () => {
		const withHost: Settings = {
			...current,
			items: [item({ key: 'smtp_host', group: 'email', value: 'mailpit', source: 'panel' })]
		};
		expect(collectChanges(form({ smtp_host: ' ' }), withHost)).toEqual({ smtp_host: null });
	});
	it('leaves out a field the page did not show', () => {
		expect(collectChanges(form({}), current)).toEqual({});
	});
});

describe('turnsRealSendingOn', () => {
	const off = { ...current, sendsExternally: false };
	it('is true when test mode goes off with a real provider', () => {
		expect(
			turnsRealSendingOn(off, { dryRun: false, emailProvider: 'sendgrid', smsProvider: 'fake' })
		).toBe(true);
		expect(
			turnsRealSendingOn(off, { dryRun: false, emailProvider: 'mailpit', smsProvider: 'smsplanet' })
		).toBe(true);
	});
	it('is false in test mode or with local providers only', () => {
		expect(
			turnsRealSendingOn(off, { dryRun: true, emailProvider: 'sendgrid', smsProvider: 'smsplanet' })
		).toBe(false);
		expect(
			turnsRealSendingOn(off, { dryRun: false, emailProvider: 'mailpit', smsProvider: 'fake' })
		).toBe(false);
	});
	it('treats the local SMSPlanet mock as test sending', () => {
		const mock = { dryRun: false, emailProvider: 'mailpit', smsProvider: 'smsplanet' };
		expect(turnsRealSendingOn(off, { ...mock, smsBaseUrl: 'http://localhost:8026' })).toBe(false);
		expect(turnsRealSendingOn(off, { ...mock, smsBaseUrl: 'http://smsplanet-mock:8026' })).toBe(
			false
		);
		expect(turnsRealSendingOn(off, { ...mock, smsBaseUrl: 'https://api2.smsplanet.pl' })).toBe(
			true
		);
	});
	it('is false when real sending is already on', () => {
		expect(
			turnsRealSendingOn(
				{ ...current, sendsExternally: true },
				{ dryRun: false, emailProvider: 'sendgrid', smsProvider: 'fake' }
			)
		).toBe(false);
	});
});

describe('layout', () => {
	it('places every provider field under exactly one provider', () => {
		const email = Object.values(layout.email.byProvider).flat();
		expect(new Set(email).size).toBe(email.length);
		expect(layout.email.byProvider.sendgrid).not.toContain('smtp_host');
		expect(placedKeys.has('dry_run')).toBe(true);
	});
});

describe('isLocalHost', () => {
	it.each([
		'localhost',
		' LocalHost ',
		'mailpit',
		'smtp.localhost',
		'127.0.0.1',
		'127.1.2.3',
		'::1',
		'[::1]'
	])('%s is local', (host) => expect(isLocalHost(host)).toBe(true));
	it.each(['smtp.szkola.example', '10.0.0.5', '', 'mailpit.example.test', '128.0.0.1'])(
		'%s is not local',
		(host) => expect(isLocalHost(host)).toBe(false)
	);
});

describe('sendsExternally with an SMTP server', () => {
	const live = { dryRun: false, emailProvider: 'mailpit', smsProvider: 'fake' };
	it('counts a relay that is not local, like the backend', () => {
		expect(sendsExternally({ ...live, smtpHost: 'smtp.szkola.example' })).toBe(true);
		expect(sendsExternally({ ...live, smtpHost: 'localhost' })).toBe(false);
		expect(sendsExternally({ ...live, smtpHost: 'mailpit' })).toBe(false);
	});
	it('assumes the local default when the host is not known', () => {
		expect(sendsExternally(live)).toBe(false);
	});
	it('never counts in test mode', () => {
		expect(sendsExternally({ ...live, dryRun: true, smtpHost: 'smtp.szkola.example' })).toBe(false);
	});
});

describe('testFailureOf', () => {
	const apiError = (code: string) => new ApiError(502, 'x', { code, message: 'english detail' });
	it('explains a rejected key with the SendGrid region', () => {
		const got = testFailureOf(apiError('provider_credentials'));
		expect(got.status).toBe(502);
		expect(got.failure).toContain('region');
		expect(got.failure).not.toContain('english detail');
	});
	it('explains an unverified sender', () => {
		expect(testFailureOf(apiError('provider_sender_unverified')).failure).toContain(
			'Sender Authentication'
		);
	});
	it('keeps the generic text for other provider errors', () => {
		expect(testFailureOf(apiError('provider_error')).failure).toContain('english detail');
	});
});
