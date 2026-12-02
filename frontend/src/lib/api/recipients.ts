// Endpoints of the recipients domain (DEV A), see docs/api/openapi.yaml.
import { api, ApiError } from './client';

export type RecipientType = 'parent' | 'student';

export type ImportedRecipient = {
	firstName: string;
	lastName: string;
	email: string | null;
	phone: string | null;
	type: RecipientType;
	classes: string[];
	/** Optional "preferencja" column; absent from older responses. */
	contactPreference?: ContactPreference | null;
};

export type ImportFieldError = {
	field:
		| 'first_name'
		| 'last_name'
		| 'type'
		| 'email'
		| 'phone'
		| 'classes'
		| 'contact'
		| 'contact_preference'
		| 'encoding'
		| 'row';
	message: string;
};

export type ImportDuplicate = {
	row: number;
	field: 'email' | 'phone';
	duplicateOfRow?: number;
	existingRecipientId?: string;
};

export type ImportReport = {
	valid: { row: number; recipient: ImportedRecipient }[];
	invalid: { row: number; errors: ImportFieldError[] }[];
	duplicates: ImportDuplicate[];
};

export const importFileErrorCodes = [
	'invalid_request',
	'missing_file',
	'empty_file',
	'missing_columns',
	'invalid_header',
	'unsupported_format',
	'file_too_large',
	'too_many_rows',
	'unclosed_quote',
	'internal'
] as const;

export type ImportFileError = {
	code: (typeof importFileErrorCodes)[number];
	message: string;
};

/** Checks an import file without storing anything: POST /recipients/import/check. */
export function checkImportFile(
	file: File,
	fetch?: typeof globalThis.fetch
): Promise<ImportReport> {
	const body = new FormData();
	body.append('file', file);
	return api<ImportReport>('/recipients/import/check', { method: 'POST', body, fetch });
}

/**
 * Imports a file: POST /recipients/import. Stores the valid rows (all or
 * none) and returns the same report as the check, where valid are the rows
 * actually stored.
 */
export function importFile(file: File, fetch?: typeof globalThis.fetch): Promise<ImportReport> {
	const body = new FormData();
	body.append('file', file);
	return api<ImportReport>('/recipients/import', { method: 'POST', body, fetch });
}

/** Returns the whole-file error the backend reported, if err carries one. */
export function importFileError(err: unknown): ImportFileError | undefined {
	if (!(err instanceof ApiError) || typeof err.body !== 'object' || err.body === null) {
		return undefined;
	}
	const { code, message } = err.body as Record<string, unknown>;
	const known: readonly string[] = importFileErrorCodes;
	if (typeof code !== 'string' || !known.includes(code) || typeof message !== 'string') {
		return undefined;
	}
	return { code: code as ImportFileError['code'], message };
}

/** The Notion import report (ADR-0017): the file report plus each row's Notion page. */
export type NotionImportReport = ImportReport & {
	pageCount: number;
	pages: { row: number; pageId: string; url: string }[];
};

export const notionImportErrorCodes = [
	'notion_not_configured',
	'notion_invalid_config',
	'notion_ambiguous_source',
	'notion_no_source',
	'notion_unauthorized',
	'notion_not_found',
	'notion_unavailable',
	'empty_file',
	'missing_columns',
	'too_many_rows',
	'internal'
] as const;

export type NotionImportError = {
	code: (typeof notionImportErrorCodes)[number];
	message: string;
};

/** Checks the Notion database set in the panel without storing anything. */
export function checkNotionImport(fetch?: typeof globalThis.fetch): Promise<NotionImportReport> {
	return api<NotionImportReport>('/recipients/import/notion/check', { method: 'POST', fetch });
}

/**
 * Imports the Notion database set in the panel: stores the valid rows (all or
 * none). The database is read again, so the report can differ from the check.
 */
export function importFromNotion(fetch?: typeof globalThis.fetch): Promise<NotionImportReport> {
	return api<NotionImportReport>('/recipients/import/notion', { method: 'POST', fetch });
}

/** Returns the whole-import error the backend reported, if err carries one. */
export function notionImportError(err: unknown): NotionImportError | undefined {
	if (!(err instanceof ApiError) || typeof err.body !== 'object' || err.body === null) {
		return undefined;
	}
	const { code, message } = err.body as Record<string, unknown>;
	const known: readonly string[] = notionImportErrorCodes;
	if (typeof code !== 'string' || !known.includes(code) || typeof message !== 'string') {
		return undefined;
	}
	return { code: code as NotionImportError['code'], message };
}

export type Channel = 'email' | 'sms';

export type ContactIssue = { channel: Channel; reason: 'missing' | 'invalid' };

/** The channel a recipient would rather get messages on; null = no preference. */
export type ContactPreference = Channel;

export type Recipient = {
	id: string;
	firstName: string;
	lastName: string;
	email: string | null;
	phone: string | null;
	type: RecipientType;
	/** Normalized class names (ADR-0009): a student's class, or the classes of a parent's children. */
	classes: string[];
	/** Preferred channel for batches sent according to preferences; null = none. */
	contactPreference?: ContactPreference | null;
	/** Custom groups; only in getRecipient. */
	groupIds?: string[];
	/** Channels the recipient cannot be reached on; empty when both work. */
	issues: ContactIssue[];
	createdAt: string;
	updatedAt: string;
};

export type RecipientInput = {
	firstName: string;
	lastName: string;
	email: string | null;
	phone: string | null;
	/** '' lets the backend report a missing type together with the other field errors. */
	type: RecipientType | '';
	/** Replaces the classes; the backend normalizes "3 a" to "3A". */
	classes: string[];
	/** null clears the preference; omitted keeps it. */
	contactPreference?: ContactPreference | null;
};

export type RecipientPage = { items: Recipient[]; total: number };

export type RecipientSortField = 'name' | 'type' | 'class' | 'email' | 'phone';
export type SortOrder = 'asc' | 'desc';

export type RecipientListQuery = {
	q?: string;
	type?: RecipientType;
	/** Only recipients of this class (ADR-0009). */
	class?: string;
	issue?: Channel;
	sort?: RecipientSortField;
	order?: SortOrder;
	limit?: number;
	offset?: number;
};

/** GET /recipients: one page, sorted by last name and first name. */
export function listRecipients(
	query: RecipientListQuery,
	fetch?: typeof globalThis.fetch
): Promise<RecipientPage> {
	const params = new URLSearchParams();
	for (const [key, value] of Object.entries(query)) {
		if (value !== undefined && value !== '') params.set(key, String(value));
	}
	const search = params.size > 0 ? `?${params}` : '';
	return api<RecipientPage>(`/recipients${search}`, { fetch });
}

/**
 * Every recipient matching `query`, read 200 at a time (the API's page maximum).
 * For lists that must be complete, like the people with contact problems.
 */
export async function listAllRecipients(
	query: Omit<RecipientListQuery, 'limit' | 'offset'>,
	fetch?: typeof globalThis.fetch
): Promise<Recipient[]> {
	const all: Recipient[] = [];
	for (let offset = 0; ; offset += 200) {
		const page = await listRecipients({ ...query, limit: 200, offset }, fetch);
		all.push(...page.items);
		if (page.items.length === 0 || all.length >= page.total) return all;
	}
}

/** The RecipientDuplicates schema: people of one type sharing a first and last name. */
export type RecipientDuplicateGroup = { name: string; recipients: Recipient[] };

/** GET /recipients/duplicates: possible duplicates in the base (admin only). */
export async function listDuplicates(
	fetch?: typeof globalThis.fetch
): Promise<RecipientDuplicateGroup[]> {
	const res = await api<{ items: RecipientDuplicateGroup[] }>('/recipients/duplicates', { fetch });
	return res.items;
}

/** The RecipientLookup schema: a recipient without e-mail or phone. */
export type RecipientLookup = Pick<
	Recipient,
	'id' | 'firstName' | 'lastName' | 'type' | 'classes' | 'issues'
>;

export type RecipientLookupPage = { items: RecipientLookup[]; total: number };

/**
 * GET /recipients/lookup: the composer's search for picking individual people
 * and exclusions. Open to senders; q matches names only.
 */
export function lookupRecipients(
	query: Omit<RecipientListQuery, 'issue'> & { ids?: readonly string[] },
	fetch?: typeof globalThis.fetch
): Promise<RecipientLookupPage> {
	const params = new URLSearchParams();
	for (const [key, value] of Object.entries(query)) {
		if (Array.isArray(value)) {
			if (value.length > 0) params.set(key, value.join(','));
		} else if (value !== undefined && value !== '') {
			params.set(key, String(value));
		}
	}
	const search = params.size > 0 ? `?${params}` : '';
	return api<RecipientLookupPage>(`/recipients/lookup${search}`, { fetch });
}

/** The largest page and ids list GET /recipients/lookup accepts (openapi: maximum). */
const lookupMaxPage = 200;

/**
 * Names ("Nazwisko Imię") of the given recipients from GET /recipients/lookup?ids=,
 * up to 200 IDs per call. Senders may not call GET /recipients/{id}, so this is how
 * a history page names people who are not in the batch snapshot, e.g. the excluded
 * ones. IDs that no longer exist are missing from the map.
 */
export async function lookupNames(
	ids: readonly string[],
	fetch?: typeof globalThis.fetch
): Promise<Map<string, string>> {
	const unique = [...new Set(ids)];
	const names = new Map<string, string>();
	for (let i = 0; i < unique.length; i += lookupMaxPage) {
		const chunk = unique.slice(i, i + lookupMaxPage);
		const page = await lookupRecipients({ ids: chunk, limit: lookupMaxPage }, fetch);
		for (const r of page.items) names.set(r.id, `${r.lastName} ${r.firstName}`.trim());
	}
	return names;
}

/** The RecipientContactFix schema: only the channels to fill in. */
export type RecipientContactFix = { email?: string; phone?: string };

/**
 * PATCH /recipients/{id}/contact: fills in a missing or invalid e-mail or phone
 * (ADR-0013). Open to senders; it never returns contact data, and a working
 * channel answers 409 contact_not_fixable.
 */
export function fixRecipientContact(
	id: string,
	fix: RecipientContactFix,
	fetch?: typeof globalThis.fetch
): Promise<RecipientLookup> {
	return api<RecipientLookup>(`/recipients/${encodeURIComponent(id)}/contact`, {
		method: 'PATCH',
		body: fix,
		fetch
	});
}

export function getRecipient(id: string, fetch?: typeof globalThis.fetch): Promise<Recipient> {
	return api<Recipient>(`/recipients/${encodeURIComponent(id)}`, { fetch });
}

export function createRecipient(
	input: RecipientInput,
	fetch?: typeof globalThis.fetch
): Promise<Recipient> {
	return api<Recipient>('/recipients', { method: 'POST', body: input, fetch });
}

export function updateRecipient(
	id: string,
	input: RecipientInput,
	fetch?: typeof globalThis.fetch
): Promise<Recipient> {
	return api<Recipient>(`/recipients/${encodeURIComponent(id)}`, {
		method: 'PUT',
		body: input,
		fetch
	});
}

export function deleteRecipient(id: string, fetch?: typeof globalThis.fetch): Promise<void> {
	return api<void>(`/recipients/${encodeURIComponent(id)}`, { method: 'DELETE', fetch });
}

export type RecipientCounts = {
	total: number;
	parents: number;
	students: number;
	/** People without a working e-mail (missing or invalid). */
	noEmail: number;
	/** People without a working phone number (missing or invalid). */
	noPhone: number;
	/** People without a working e-mail and phone at once. */
	unreachable: number;
};

/** The RecipientStats schema of GET /recipients/stats. */
type RecipientStats = {
	total: number;
	parents: number;
	students: number;
	withoutEmail: number;
	withoutPhone: number;
	unreachable: number;
};

/** Counts for the data-quality panel: GET /recipients/stats, one exact query. */
export async function getRecipientCounts(
	fetch?: typeof globalThis.fetch
): Promise<RecipientCounts> {
	const s = await api<RecipientStats>('/recipients/stats', { fetch });
	return {
		total: s.total,
		parents: s.parents,
		students: s.students,
		noEmail: s.withoutEmail,
		noPhone: s.withoutPhone,
		unreachable: s.unreachable
	};
}
