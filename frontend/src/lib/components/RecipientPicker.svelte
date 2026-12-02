<!--
	Table for picking recipients: filters as you type (name, type, class), pages
	through the whole base and selects with checkboxes, so you see who exists
	before searching. Reads GET /recipients/lookup, which is open to senders and
	returns no contact data. The first page comes from the route's load.
-->
<script lang="ts">
	import { untrack } from 'svelte';
	import { goto } from '$app/navigation';
	import { page as appPage } from '$app/state';
	import { loginHref } from '$lib/access';
	import { sessionExpired } from '$lib/api/client';
	import {
		lookupRecipients,
		type RecipientLookup,
		type RecipientLookupPage
	} from '$lib/api/recipients';
	import { issueHint, issueText, recipientTypeLabel } from '$lib/format/recipients';
	import Icon from './Icon.svelte';
	import {
		collectMatching,
		emptyFilters,
		pageSelection,
		pickerPageCount,
		pickerQuery,
		type PickerFilters
	} from './recipientPicker';

	// Wait for a pause in typing before asking the backend again.
	const SEARCH_DELAY_MS = 250;

	type Props = {
		/** The unfiltered first page, loaded server-side; null when that failed. */
		initial: RecipientLookupPage | null;
		pageSize: number;
		selectedIds: ReadonlySet<string>;
		/** Rows shown but not selectable, e.g. people already in the group. */
		lockedIds?: ReadonlySet<string>;
		lockedLabel?: string;
		/** Called with the people to select (selected = true) or deselect. */
		ontoggle: (people: RecipientLookup[], selected: boolean) => void;
		/** Accessible name of the table. */
		caption: string;
		/** Rows to flag without locking them, e.g. people excluded from the message. */
		markedIds?: ReadonlySet<string>;
		markedLabel?: string;
		/** Changing it reloads the current page, e.g. after someone's contact data was fixed. */
		reloadKey?: number;
	};

	let {
		initial,
		pageSize,
		selectedIds,
		lockedIds = new Set<string>(),
		lockedLabel = '',
		ontoggle,
		caption,
		markedIds = new Set<string>(),
		markedLabel = '',
		reloadKey = 0
	}: Props = $props();

	const uid = $props.id();

	let filters = $state<PickerFilters>({ ...emptyFilters });
	let page = $state(1);
	// Only the first render uses `initial`; after that the picker asks the API itself.
	let result = $state<RecipientLookupPage | null>(null);
	let loading = $state(false);
	let failure = $state<string | null>(null);
	let latest = 0;
	let timer: ReturnType<typeof setTimeout> | undefined;

	const shown = $derived(result ?? initial);
	const lastPage = $derived(shown ? pickerPageCount(shown.total, pageSize) : 1);
	const filtered = $derived(filters.q.trim() !== '' || filters.type !== '' || filters.klasa !== '');
	const headState = $derived(shown ? pageSelection(shown.items, selectedIds, lockedIds) : 'none');
	const selectableOnPage = $derived(shown ? shown.items.filter((r) => !lockedIds.has(r.id)) : []);

	async function load(delay: number) {
		clearTimeout(timer);
		const req = ++latest;
		loading = true;
		failure = null;
		timer = setTimeout(async () => {
			try {
				const res = await lookupRecipients(pickerQuery(filters, page, pageSize));
				if (req === latest) result = res;
			} catch (err) {
				if (sessionExpired(err)) {
					return void goto(loginHref(appPage.url.pathname, appPage.url.search));
				}
				if (req === latest) failure = 'Nie udało się pobrać listy odbiorców. Spróbuj ponownie.';
			} finally {
				if (req === latest) loading = false;
			}
		}, delay);
	}

	// Reload the page shown when the parent says the data changed (not on the first render).
	let seenReloadKey = untrack(() => reloadKey);
	$effect(() => {
		if (reloadKey === seenReloadKey) return;
		seenReloadKey = reloadKey;
		void load(0);
	});

	let selectingAll = $state(false);
	let selectAllNote = $state<string | null>(null);

	async function selectAllMatching() {
		selectingAll = true;
		selectAllNote = null;
		try {
			const { people, truncated } = await collectMatching((q) => lookupRecipients(q), filters);
			const selectable = people.filter((r) => !lockedIds.has(r.id));
			ontoggle(selectable, true);
			selectAllNote = truncated
				? `Zaznaczono pierwsze ${selectable.length} osób — zawęź filtry, żeby wybrać resztę.`
				: `Zaznaczono ${selectable.length} pasujących osób.`;
		} catch (err) {
			if (sessionExpired(err)) {
				return void goto(loginHref(appPage.url.pathname, appPage.url.search));
			}
			selectAllNote = 'Nie udało się zaznaczyć wszystkich. Spróbuj ponownie.';
		} finally {
			selectingAll = false;
		}
	}

	function onFilter(delay: number) {
		selectAllNote = null;
		page = 1;
		void load(delay);
	}

	function goTo(p: number) {
		page = p;
		void load(0);
	}

	function clearFilters() {
		filters = { ...emptyFilters };
		onFilter(0);
	}

	function toggleRow(r: RecipientLookup, e: Event) {
		ontoggle([r], (e.currentTarget as HTMLInputElement).checked);
	}

	function toggleHead() {
		ontoggle(selectableOnPage, headState !== 'all');
	}

	// A click anywhere on a row ticks it, not only on the small checkbox. Clicks on
	// the checkbox or the name label already do that themselves.
	function rowClick(r: RecipientLookup, e: MouseEvent) {
		if (lockedIds.has(r.id)) return;
		if (e.target instanceof Element && e.target.closest('input, label, a, button')) return;
		ontoggle([r], !selectedIds.has(r.id));
	}

	// The search box lives inside other forms (the composer); Enter must not submit them.
	function swallowEnter(e: KeyboardEvent) {
		if (e.key === 'Enter') e.preventDefault();
	}
</script>

<div class="picker">
	<div class="filters">
		<label class="grow">
			Szukaj
			<span class="search-field">
				<Icon name="search" />
				<input
					type="search"
					bind:value={filters.q}
					oninput={() => onFilter(SEARCH_DELAY_MS)}
					onkeydown={swallowEnter}
					maxlength="100"
					placeholder="Imię lub nazwisko"
					autocomplete="off"
				/>
			</span>
		</label>
		<label>
			Typ
			<select bind:value={filters.type} onchange={() => onFilter(0)}>
				<option value="">wszyscy</option>
				<option value="parent">rodzice</option>
				<option value="student">uczniowie</option>
			</select>
		</label>
		<label>
			Klasa
			<input
				bind:value={filters.klasa}
				oninput={() => onFilter(SEARCH_DELAY_MS)}
				onkeydown={swallowEnter}
				maxlength="6"
				size="5"
				placeholder="np. 3A"
				autocomplete="off"
			/>
		</label>
		<button
			type="button"
			class="ghost clear"
			class:hidden={!filtered}
			onclick={clearFilters}
			tabindex={filtered ? undefined : -1}
			aria-hidden={filtered ? undefined : 'true'}
		>
			<Icon name="x" /> Wyczyść
		</button>
	</div>

	<div class="status" aria-live="polite">
		<span class="count">
			{#if loading}
				<span class="spinner"></span> Szukam…
			{:else if shown}
				{filtered ? 'Pasujących osób' : 'Osób w bazie'}: <strong>{shown.total}</strong>
			{/if}
			{#if selectedIds.size > 0}
				<span class="badge info">zaznaczono {selectedIds.size}</span>
			{/if}
		</span>
		{#if !loading && shown && filtered && shown.total > shown.items.length}
			<button
				type="button"
				class="small"
				disabled={selectingAll}
				aria-busy={selectingAll}
				onclick={selectAllMatching}
			>
				{#if selectingAll}<span class="spinner"></span> Zaznaczam…{:else}<Icon name="check" /> Zaznacz
					wszystkich pasujących ({shown.total}){/if}
			</button>
		{/if}
	</div>
	{#if selectAllNote}<p class="hint note">{selectAllNote}</p>{/if}

	{#if failure || !shown}
		<div class="error" role="alert">
			<p>
				{failure ?? 'Nie udało się pobrać listy odbiorców.'}
				<button type="button" class="link" onclick={() => load(0)}>Spróbuj ponownie</button>
			</p>
		</div>
	{:else if shown.items.length === 0}
		<div class="empty">
			<Icon name={filtered ? 'search' : 'users'} size={20} />
			<p>
				{#if filtered}Nikt nie pasuje do tych filtrów{:else}Baza odbiorców jest pusta{/if}
			</p>
		</div>
	{:else}
		<div class="scroll" class:busy={loading}>
			<table>
				<caption class="visually-hidden">{caption}</caption>
				<thead>
					<tr>
						<th class="check">
							<input
								type="checkbox"
								checked={headState === 'all'}
								indeterminate={headState === 'some'}
								disabled={selectableOnPage.length === 0}
								onchange={toggleHead}
								aria-label="Zaznacz wszystkich na tej stronie"
							/>
						</th>
						<th>Nazwisko i imię</th>
						<th>Typ</th>
						<th>Klasa</th>
						<th>Uwagi</th>
					</tr>
				</thead>
				<tbody>
					{#each shown.items as r (r.id)}
						{@const locked = lockedIds.has(r.id)}
						{@const id = `${uid}-${r.id}`}
						<!-- The checkbox is the keyboard control; the row click is a mouse shortcut. -->
						<tr class:selected={selectedIds.has(r.id)} class:locked onclick={(e) => rowClick(r, e)}>
							<td class="check">
								<input
									{id}
									type="checkbox"
									checked={locked || selectedIds.has(r.id)}
									disabled={locked}
									onchange={(e) => toggleRow(r, e)}
								/>
							</td>
							<td>
								<label for={id}>{r.lastName} {r.firstName}</label>
								{#if locked && lockedLabel}<span class="locked-label">{lockedLabel}</span>{/if}
								{#if markedIds.has(r.id) && markedLabel}<span class="badge danger marked"
										>{markedLabel}</span
									>{/if}
							</td>
							<td>{recipientTypeLabel(r.type)}</td>
							<td>
								{#if r.classes.length > 0}{r.classes.join(', ')}{:else}<span class="muted">—</span
									>{/if}
							</td>
							<td>
								<span class="issues">
									{#each r.issues as issue (issue.channel)}
										<span class="badge warning" title={issueHint(issue)}>{issueText(issue)}</span>
									{/each}
								</span>
							</td>
						</tr>
					{/each}
				</tbody>
			</table>
		</div>

		{#if lastPage > 1}
			<nav class="pager" aria-label="Strony listy odbiorców">
				<button type="button" disabled={page <= 1} onclick={() => goTo(page - 1)}>
					<Icon name="chevron-left" /> Poprzednia
				</button>
				<span>Strona {page} z {lastPage}</span>
				<button type="button" disabled={page >= lastPage} onclick={() => goTo(page + 1)}>
					Następna <Icon name="chevron-right" />
				</button>
			</nav>
		{/if}
	{/if}
</div>

<style>
	.picker {
		margin: var(--space-2) 0 var(--space-4);
	}
	.filters {
		margin: 0 0 var(--space-3);
	}
	.grow {
		flex: 1 1 14rem;
	}
	.clear.hidden {
		visibility: hidden;
	}
	/* One line high whatever it says, so the table below never jumps. */
	.status {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		justify-content: space-between;
		gap: var(--space-2) var(--space-3);
		min-height: 2rem;
		margin: 0 0 var(--space-2);
		color: var(--color-text-muted);
		font-size: var(--text-sm);
	}
	.count {
		display: inline-flex;
		align-items: center;
		gap: var(--space-2);
	}
	.count strong {
		color: var(--color-text);
		font-variant-numeric: tabular-nums;
	}
	.note {
		margin: 0 0 var(--space-2);
	}
	.scroll {
		overflow-x: auto;
		transition: opacity var(--dur) var(--ease);
	}
	.scroll table {
		margin-bottom: 0;
	}
	.busy {
		opacity: 0.55;
	}
	.check {
		width: 2.75rem;
		text-align: center;
		vertical-align: middle;
	}
	tbody tr {
		cursor: pointer;
	}
	tbody label {
		cursor: pointer;
		font-weight: 500;
	}
	tr.selected > :global(*) {
		background: var(--color-primary-soft);
	}
	tbody tr.selected:hover > :global(*) {
		background: color-mix(in srgb, var(--color-primary-soft) 70%, var(--color-surface-hover));
	}
	tr.locked {
		color: var(--color-text-muted);
		cursor: default;
	}
	tr.locked label {
		cursor: default;
	}
	.locked-label {
		margin-left: var(--space-2);
		font-size: var(--text-sm);
	}
	.marked {
		margin-left: var(--space-2);
	}
	.issues {
		display: flex;
		flex-wrap: wrap;
		gap: var(--space-1);
	}
	.empty {
		margin: 0;
	}
</style>
