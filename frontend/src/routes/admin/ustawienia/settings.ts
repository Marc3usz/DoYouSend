// The sending-settings form (ADR-0018): Polish labels, turning the submitted
// form into a PATCH body, and backend errors into messages.
import { ApiError } from '$lib/api/client';
import { errorBody } from '$lib/api/errors';
import type { SettingItem, Settings } from '$lib/api/admin';

/** What the administrator types to confirm real sending. */
export const CONFIRM_PHRASE = 'WYSYŁAJ';

export const groupLabels: Record<SettingItem['group'], string> = {
	general: 'Tryb wysyłki',
	email: 'E-mail',
	sms: 'SMS',
	replies: 'Odpowiedzi',
	notion: 'Import odbiorców z Notion'
};

type Label = { label: string; hint?: string };

export const settingLabels: Record<string, Label> = {
	dry_run: {
		label: 'Tryb testowy (DRY_RUN)',
		hint: 'Włączony: nic nie wychodzi poza serwer, wysyłka jest tylko zapisywana.'
	},
	email_provider: {
		label: 'Operator e-mail',
		hint: 'mailpit = lokalna skrzynka testowa, sendgrid = prawdziwa wysyłka.'
	},
	email_from: {
		label: 'Nadawca e-mail',
		hint: 'Np. Szkoła Podstawowa nr 1 <sekretariat@example.test>'
	},
	email_reply_to: {
		label: 'Adres do odpowiedzi dla wysyłek ze wspólnego adresu',
		hint: 'Gdzie trafią odpowiedzi na e-maile wysłane ze wspólnego adresu szkoły. Pusty = na adres nadawcy.'
	},
	email_sender_default: {
		label: 'Domyślny nadawca e-maili',
		hint: 'Własny adres działa, gdy operator go przyjmie (np. po uwierzytelnieniu domeny szkoły). Wspólny adres szkoły to zawsze nadawca powyżej.'
	},
	smtp_host: { label: 'Serwer SMTP', hint: 'W Dockerze: mailpit, przy make dev-api: localhost.' },
	smtp_port: { label: 'Port SMTP' },
	smtp_username: { label: 'Login SMTP' },
	smtp_password: { label: 'Hasło SMTP' },
	sendgrid_api_key: {
		label: 'Klucz API SendGrid',
		hint: 'Uprawnienia: Mail Send, Sender Verification, odczyt Credits.'
	},
	sendgrid_sandbox: {
		label: 'Sandbox SendGrid',
		hint: 'SendGrid sprawdza wiadomość, ale jej nie doręcza.'
	},
	sendgrid_region: {
		label: 'Region danych SendGrid',
		hint: 'Unia Europejska jest zalecana; musi się zgadzać z regionem konta SendGrid.'
	},
	sendgrid_webhook_public_key: {
		label: 'Klucz publiczny webhooka zdarzeń SendGrid',
		hint: 'Z ustawień Event Webhook (Signed Event Webhook). Pusty = statusy doręczeń wyłączone.'
	},
	sendgrid_sender_address: {
		label: 'Adres szkoły (ulica)',
		hint: 'Pokazywany w e-mailu weryfikacji nadawców.'
	},
	sendgrid_sender_city: { label: 'Miasto' },
	sendgrid_sender_zip: { label: 'Kod pocztowy' },
	sendgrid_sender_country: { label: 'Kraj' },
	sms_provider: {
		label: 'Operator SMS',
		hint: 'fake = SMS-y tylko w historii, smsplanet = prawdziwa bramka SMSPlanet.'
	},
	smsplanet_api_token: {
		label: 'Token API SMSPlanet',
		hint: 'Z panelu SMSPlanet: Ustawienia → API. Uprawnienia do wysyłki i odczytu salda.'
	},
	smsplanet_base_url: {
		label: 'Adres API SMSPlanet',
		hint: 'Pusty = produkcyjne API. Lokalnie atrapa: http://localhost:8026 (w Dockerze http://smsplanet-mock:8026).'
	},
	smsplanet_webhook_key: {
		label: 'Klucz podpisu powiadomień o doręczeniu',
		hint: 'Z panelu SMSPlanet (Webhooki). Pusty = statusy doręczeń SMS wyłączone.'
	},
	smsplanet_inbound_token: {
		label: 'Sekret adresu odpowiedzi SMS',
		hint: 'Bramka przekazuje odpowiedzi na https://<adres API>/providers/sms/smsplanet/inbound/<sekret>. Pusty = odpowiedzi SMS nie są przyjmowane.'
	},
	sms_two_way_number: {
		label: 'Numer do odpowiedzi (2WAY)',
		hint: 'SMS-y, na które można odpowiedzieć, wychodzą z tego numeru, np. +48500100199. Pusty = na SMS nie da się odpowiedzieć.'
	},
	sms_sender_name: {
		label: 'Nazwa nadawcy SMS bez odpowiedzi',
		hint: 'Dla wysyłek z wyłączonymi odpowiedziami. Musi być zarejestrowana w bramce (do 11 znaków).'
	},
	sms_test_mode: {
		label: 'Tryb testowy bramki',
		hint: 'Bramka sprawdza wiadomość, ale jej nie wysyła.'
	},
	sms_price_per_part_pln: {
		label: 'Cena części SMS (zł)',
		hint: 'Z kropką, np. 0.08. Dotyczy nowych wysyłek.'
	},
	sms_max_parts: {
		label: 'Maksymalna liczba części SMS (0 = bez limitu)',
		hint: 'Dłuższa wiadomość nie zostanie wysłana SMS-em — treść nigdy nie jest skracana.'
	},
	sms_chunk_size: {
		label: 'Numerów w jednym zapytaniu do bramki',
		hint: 'Ta sama treść do wielu osób idzie jednym zapytaniem. 1 = każdy numer osobno.'
	},
	app_url: {
		label: 'Adres aplikacji',
		hint: 'Do linków w powiadomieniach o odpowiedziach, np. https://doyousend.szkola.pl'
	},
	allow_replies_default: {
		label: 'Odbiorcy mogą odpowiadać (domyślnie)',
		hint: 'Zaznaczenie w kreatorze wiadomości; wysyłający może je zmienić dla każdej wysyłki.'
	},
	reply_routing_default: {
		label: 'Gdzie trafiają odpowiedzi e-mail',
		hint: 'Domyślnie dla całej szkoły. Adres nadawcy i ustawienia użytkownika mogą to zmienić.'
	},
	notify_on_reply_default: {
		label: 'Powiadomienie o odpowiedzi',
		hint: 'E-mail do opiekuna rozmowy, gdy ktoś odpowie (dla odpowiedzi SMS i gdy kopia nie idzie do skrzynki).'
	},
	inbound_email_domain: {
		label: 'Domena odpowiedzi e-mail',
		hint: 'Domena z rekordem MX na SendGrid Inbound Parse, np. odpowiedzi.szkola.pl. Pusta = odpowiedzi idą prosto do skrzynki nadawcy.'
	},
	inbound_email_token: {
		label: 'Sekret adresu Inbound Parse',
		hint: 'SendGrid wysyła odpowiedzi na https://<adres API>/providers/email/sendgrid/inbound/<sekret>.'
	},
	inbound_spam_threshold: {
		label: 'Próg spamu (0 = przyjmuj wszystko)',
		hint: 'Odpowiedzi z wyższym wynikiem spamu SendGrid są pomijane.'
	},
	reply_window_days: {
		label: 'Okno dopasowania odpowiedzi e-mail (dni)',
		hint: 'Odpowiedź bez znacznika rozmowy trafia do ostatniej rozmowy z tym adresem z tylu dni.'
	},
	sms_reply_window_days: {
		label: 'Okno dopasowania odpowiedzi SMS (dni)',
		hint: 'Odpowiedź SMS trafia do rozmowy, z której ostatnio wysłano SMS na ten numer w tylu dniach.'
	},
	sms_ambiguous_reply: {
		label: 'Gdy pod numer pisało ostatnio kilka osób',
		hint: 'Odpowiedź SMS nie mówi, do kogo jest. Ostatni nadawca albo kolejka administratora.'
	},
	sms_optout_keywords: {
		label: 'Słowa rezygnacji z SMS',
		hint: 'Odpowiedź złożona tylko z jednego z nich wypisuje z SMS-ów, np. STOP, REZYGNUJE.'
	},
	sms_optout_confirmation: {
		label: 'SMS potwierdzający rezygnację',
		hint: 'Wysyłany raz, gdy ktoś wypisze się słowem rezygnacji. Puste = nic nie wysyłamy.'
	},
	message_retention_days: {
		label: 'Usuwaj treść odpowiedzi po (dni, 0 = nigdy)',
		hint: 'Dotyczy odpowiedzi odbiorców i pracowników. Usuniętej treści nie da się przywrócić. Treść wysyłek w historii zostaje.'
	},
	admin_reassign_on_reply: {
		label: 'Odpowiedź administratora przejmuje rozmowę',
		hint: 'Wyłączone: administrator odpowiada, ale opiekunem zostaje nauczyciel.'
	},
	notion_token: {
		label: 'Token integracji Notion',
		hint: 'Internal Integration Secret (ntn_…) integracji z uprawnieniem tylko do odczytu.'
	},
	notion_database_id: {
		label: 'Baza Notion z odbiorcami',
		hint: 'Wklej link do bazy (⋯ → Copy link). Bazę trzeba udostępnić integracji (⋯ → Connections).'
	},
	notion_data_source_id: {
		label: 'Źródło danych Notion',
		hint: 'Tylko gdy baza ma kilka źródeł danych: ⋯ → Manage data sources → Copy ID.'
	},
	notion_property_map: {
		label: 'Mapowanie kolumn Notion',
		hint: 'Gdy kolumny nie nazywają się jak w szablonie (Imię, Nazwisko, E-mail, Telefon, Typ, Klasa), np. „Name=imię, Mail=e-mail”.'
	}
};

/** Polish names of the choices of enum settings; unknown values show as they are. */
export const optionLabels: Record<string, Record<string, string>> = {
	email_provider: { mailpit: 'Mailpit', sendgrid: 'SendGrid' },
	sms_provider: { fake: 'Testowa bramka', smsplanet: 'SMSPlanet' },
	reply_routing_default: {
		app_only: 'Tylko w aplikacji',
		app_and_mailbox: 'W aplikacji i kopia do skrzynki nadawcy',
		mailbox_only: 'Tylko w skrzynce nadawcy (bez aplikacji)'
	},
	notify_on_reply_default: {
		none: 'Bez powiadomień',
		notice: 'Krótkie powiadomienie z linkiem',
		full_copy: 'Pełna treść odpowiedzi'
	},
	sms_ambiguous_reply: {
		last_sender: 'Do ostatniego nadawcy',
		admin_queue: 'Do kolejki administratora'
	},
	sendgrid_region: { global: 'Globalny', eu: 'Unia Europejska' },
	email_sender_default: { own: 'Własny adres wysyłającego', shared: 'Wspólny adres szkoły' }
};

export function optionLabel(key: string, option: string): string {
	return optionLabels[key]?.[option] ?? option;
}

/** One line under each provider choice, so the difference is clear without the docs. */
export const providerDescriptions: Record<string, string> = {
	mailpit: 'Lokalna skrzynka testowa (http://localhost:8025). Nic nie trafia do odbiorców.',
	sendgrid:
		'Prawdziwa wysyłka e-maili przez SendGrid. Wymaga klucza API i zweryfikowanego nadawcy.',
	fake: 'SMS-y są tylko zapisywane w historii. Nic nie trafia na telefony.',
	smsplanet:
		'Prawdziwa wysyłka przez SMSPlanet. Wymaga tokenu API; odpowiedzi — numeru 2WAY i webhooków.'
};

/**
 * Which settings the page shows where. The provider fields depend on the
 * chosen provider: SMTP is only for Mailpit, the API key only for SendGrid.
 * A field that is not shown is not sent, so saving leaves it as it was.
 * Settings missing here (added to the backend later) show under "Pozostałe".
 */
export const layout = {
	email: {
		common: ['email_from', 'email_reply_to', 'email_sender_default'],
		byProvider: {
			mailpit: ['smtp_host', 'smtp_port', 'smtp_username', 'smtp_password'],
			sendgrid: [
				'sendgrid_api_key',
				'sendgrid_region',
				'sendgrid_sandbox',
				'sendgrid_webhook_public_key'
			]
		} as Record<string, string[]>,
		/** Only SendGrid uses the school address (sender verification e-mails). */
		sendgridAddress: [
			'sendgrid_sender_address',
			'sendgrid_sender_city',
			'sendgrid_sender_zip',
			'sendgrid_sender_country'
		]
	},
	sms: {
		senders: ['sms_two_way_number', 'sms_sender_name'],
		common: ['sms_price_per_part_pln', 'sms_max_parts'],
		byProvider: {
			fake: [],
			smsplanet: [
				'smsplanet_api_token',
				'smsplanet_base_url',
				'sms_test_mode',
				'smsplanet_webhook_key',
				'smsplanet_inbound_token',
				'sms_chunk_size'
			]
		} as Record<string, string[]>
	},
	replies: {
		policy: [
			'allow_replies_default',
			'reply_routing_default',
			'notify_on_reply_default',
			'admin_reassign_on_reply',
			'message_retention_days',
			'app_url'
		],
		email: [
			'inbound_email_domain',
			'inbound_email_token',
			'inbound_spam_threshold',
			'reply_window_days'
		],
		sms: [
			'sms_reply_window_days',
			'sms_ambiguous_reply',
			'sms_optout_keywords',
			'sms_optout_confirmation'
		]
	},
	notion: ['notion_token', 'notion_database_id', 'notion_data_source_id', 'notion_property_map']
};

/** Every key the layout places, to find the ones it does not know. */
export const placedKeys = new Set<string>([
	'dry_run',
	'email_provider',
	'sms_provider',
	...layout.email.common,
	...Object.values(layout.email.byProvider).flat(),
	...layout.email.sendgridAddress,
	...layout.sms.senders,
	...layout.sms.common,
	...Object.values(layout.sms.byProvider).flat(),
	...layout.replies.policy,
	...layout.replies.email,
	...layout.replies.sms,
	...layout.notion
]);

/** The providers that reach real people. */
export const realProviders = { email: 'sendgrid', sms: 'smsplanet' } as const;

export type SendingChoice = {
	dryRun: boolean;
	emailProvider: string;
	smsProvider: string;
	/** The SMTP server for the "mailpit" provider; left out means a local one. */
	smtpHost?: string;
	/** The SMSPlanet API address; empty or left out means the real one. */
	smsBaseUrl?: string;
};

/**
 * Whether mail sent to host cannot reach anybody: this machine or the Mailpit
 * container. Mirrors settings.IsLocalHost in the backend.
 */
export function isLocalHost(host: string): boolean {
	const h = host.trim().toLowerCase();
	if (h === 'localhost' || h === 'mailpit' || h === 'smsplanet-mock' || h.endsWith('.localhost')) {
		return true;
	}
	const ip = h.replace(/^\[|\]$/g, '');
	return ip === '::1' || /^127\.\d{1,3}\.\d{1,3}\.\d{1,3}$/.test(ip);
}

/**
 * Whether these choices make messages leave the server for real people. Like
 * the backend, an SMTP server other than a local one counts: any relay can
 * deliver real mail.
 */
export function sendsExternally(c: SendingChoice): boolean {
	if (c.dryRun) return false;
	if (c.emailProvider === realProviders.email) return true;
	if (c.emailProvider === 'mailpit' && c.smtpHost !== undefined && !isLocalHost(c.smtpHost)) {
		return true;
	}
	if (c.smsProvider !== realProviders.sms) return false;
	// The local SMSPlanet mock reaches nobody; anything else (or no address) is the real API.
	if (!c.smsBaseUrl) return true;
	try {
		return !isLocalHost(new URL(c.smsBaseUrl).hostname);
	} catch {
		return true;
	}
}

/**
 * Whether saving `next` switches real sending on, so the page asks for the
 * phrase before it sends anything. The backend checks again and has the last
 * word (it answers confirmation_required).
 */
export function turnsRealSendingOn(current: Settings, next: SendingChoice): boolean {
	return !current.sendsExternally && sendsExternally(next);
}

export const sourceLabels: Record<SettingItem['source'], string> = {
	panel: 'z panelu',
	env: 'z pliku .env',
	default: 'domyślne'
};

export function labelOf(key: string): Label {
	return settingLabels[key] ?? { label: key };
}

function text(data: FormData, name: string): string | null {
	const v = data.get(name);
	return typeof v === 'string' ? v : null;
}

/**
 * The PATCH values for a submitted form: only what the administrator changed.
 * An unchanged field is left out, so a value from .env is not copied into the
 * panel. A secret left empty stays as it is; "reset:<key>" drops a panel value.
 */
export function collectChanges(data: FormData, current: Settings): Record<string, string | null> {
	const out: Record<string, string | null> = {};
	for (const item of current.items) {
		if (text(data, `reset:${item.key}`) === 'on') {
			if (item.source === 'panel' || item.unreadable) out[item.key] = null;
			continue;
		}
		const v = text(data, item.key);
		if (v === null) continue;
		if (item.kind === 'secret') {
			if (v.trim() !== '') out[item.key] = v.trim();
			continue;
		}
		if (v.trim() === (item.value ?? '')) continue;
		// An emptied field is not stored as "": the panel value goes and the setting
		// falls back to .env or its default (e.g. no Reply-To, the default SMTP host).
		out[item.key] = v.trim() === '' ? null : v.trim();
	}
	return out;
}

/** The non-secret values of a rejected form, to show them again. */
export function keptValues(data: FormData, current: Settings): Record<string, string> {
	const out: Record<string, string> = {};
	for (const item of current.items) {
		const v = text(data, item.key);
		if (item.kind !== 'secret' && v !== null) out[item.key] = v;
	}
	return out;
}

/** A Polish message for a rejected save, plus per-setting messages. */
export function settingsFailureOf(err: unknown): {
	status: number;
	failure: string;
	fields: Record<string, string>;
	needsConfirmation: boolean;
} {
	const body = errorBody(err);
	switch (body?.code) {
		case 'confirmation_required':
			return {
				status: 409,
				needsConfirmation: true,
				fields: {},
				failure: `Ta zmiana włącza prawdziwą wysyłkę e-maili lub SMS-ów. Wpisz ${CONFIRM_PHRASE} w polu potwierdzenia i zapisz ponownie.`
			};
		case 'dry_run_locked':
			return {
				status: 409,
				needsConfirmation: false,
				fields: {},
				failure:
					'Na tym serwerze tryb testowy jest zablokowany (DRY_RUN_LOCK). Wyłączyć go może tylko osoba z dostępem do serwera.'
			};
		case 'batches_running':
			return {
				status: 409,
				needsConfirmation: false,
				fields: {},
				failure:
					'Trwa wysyłka wiadomości. Tryb testowy można wyłączyć, a operatora zmienić dopiero po jej zakończeniu. Nic nie zostało zapisane, spróbuj ponownie za chwilę.'
			};
		case 'invalid_input': {
			const fields: Record<string, string> = {};
			let failure = 'Popraw zaznaczone pola.';
			for (const f of body.fields) {
				if (f.field === 'config') {
					failure = `Z tymi ustawieniami nie da się uruchomić operatora: ${f.message}`;
				} else {
					fields[f.field] = fieldText(f.field);
				}
			}
			return { status: 400, needsConfirmation: false, fields, failure };
		}
	}
	const status = err instanceof ApiError && err.status < 500 ? err.status : 500;
	return {
		status,
		needsConfirmation: false,
		fields: {},
		failure: 'Nie udało się zapisać ustawień. Spróbuj ponownie za chwilę.'
	};
}

/** A Polish message for a failed test message (POST /admin/settings/test). */
export function testFailureOf(err: unknown): { status: number; failure: string } {
	const body = errorBody(err);
	switch (body?.code) {
		case 'invalid_input':
			return {
				status: 400,
				failure: 'Podaj poprawny adres e-mail albo numer telefonu, np. +48 500 100 101.'
			};
		case 'provider_credentials':
			return {
				status: 502,
				failure:
					'Operator nie przyjął klucza API albo loginu. Sprawdź, czy klucz jest wklejony w całości. Przy SendGrid sprawdź też region danych: klucz z konta w UE działa tylko z regionem „Unia Europejska”, a klucz z konta globalnego tylko z „Globalny”.'
			};
		case 'provider_sender_unverified':
			return {
				status: 502,
				failure:
					'Operator nie przyjmuje adresu nadawcy. Zweryfikuj ten adres albo całą domenę u operatora (w SendGrid: Settings → Sender Authentication) albo wpisz adres, który jest już zweryfikowany.'
			};
		case 'provider_error':
			// The provider's text is the only useful detail (e.g. a rejected key).
			return { status: 502, failure: `Operator odrzucił wiadomość testową: ${body.message}` };
	}
	const status = err instanceof ApiError && err.status < 500 ? err.status : 500;
	return {
		status,
		failure: 'Nie udało się wysłać wiadomości testowej. Spróbuj ponownie za chwilę.'
	};
}

function fieldText(key: string): string {
	switch (key) {
		case 'sms_price_per_part_pln':
			return 'Podaj cenę z kropką, np. 0.08 (najwyżej 3 miejsca po przecinku).';
		case 'smtp_port':
			return 'Podaj numer portu od 1 do 65535.';
		case 'sms_max_parts':
			return 'Podaj liczbę całkowitą od 0 do 1000 (0 = bez limitu).';
		case 'email_reply_to':
			return 'Podaj adres e-mail, np. sekretariat@example.test, albo zostaw puste.';
		case 'email_from':
			return 'Podaj adres, np. Szkoła <sekretariat@example.test>.';
		case 'sms_two_way_number':
			return 'Podaj numer telefonu, np. +48500100199, albo zostaw puste.';
		case 'smsplanet_base_url':
		case 'app_url':
			return 'Podaj adres zaczynający się od http:// albo https://.';
		case 'inbound_email_domain':
			return 'Podaj samą domenę, np. odpowiedzi.szkola.pl.';
		case 'sms_chunk_size':
		case 'reply_window_days':
		case 'sms_reply_window_days':
			return 'Podaj liczbę całkowitą od 1 do 1000.';
		case 'inbound_spam_threshold':
			return 'Podaj liczbę całkowitą od 0 do 1000.';
		case 'sms_optout_keywords':
			return 'Podaj co najmniej jedno słowo, np. STOP, REZYGNUJE.';
		case 'sms_optout_confirmation':
			return 'Skróć tekst: potwierdzenie może mieć najwyżej 2 części SMS.';
		case 'message_retention_days':
			return 'Podaj 0 (nigdy) albo liczbę dni od 30 do 1000.';
		case 'notion_database_id':
		case 'notion_data_source_id':
			return 'Wklej link skopiowany z Notion albo identyfikator (32 znaki).';
		case 'notion_property_map':
			return 'Podaj pary „kolumna w Notion=kolumna importu” oddzielone przecinkami, np. Name=imię, Mail=e-mail.';
		default:
			return 'Niepoprawna wartość.';
	}
}
