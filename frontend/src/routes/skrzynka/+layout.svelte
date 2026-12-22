<script lang="ts">
	import { onMount, tick } from 'svelte';
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { listConversations, type ConversationSummary } from '$lib/api/conversations';
	import Icon from '$lib/components/Icon.svelte';
	import { toasts } from '$lib/components/feedback.svelte';
	import { onInboxRefresh, refreshInbox } from '$lib/inbox/refresh';
	import type { LayoutProps } from './$types';
	import { archive, listHref, putBackUnread, rowOf, threadHref } from './actions';
	import { provideListedConversations } from './context';
	import {
		channelLabels,
		dateTimeText,
		keepOpen,
		listFilter,
		personText,
		previewText,
		shortDateText,
		stateLabels,
		type StateParam,
		type View
	} from './format';
	import ShortcutHelp from './ShortcutHelp.svelte';
	import { commandFor, isTyping, setShortcutsEnabled, shortcutsEnabled } from './shortcuts';

	let { data, children }: LayoutProps = $props();

	const openId = $derived(page.params.id ?? null);
	// Replaced by fresher copies until the filters change. Two steps on purpose:
	// `data` is renewed by every navigation, and only a really new list may win.
	const loaded = $derived(data.conversations);
	let conversations = $derived(loaded);
	const items = $derived(conversations?.items ?? []);
	provideListedConversations(() => items);
	const pages = $derived(
		conversations ? Math.max(1, Math.ceil(conversations.total / data.pageSize)) : 1
	);

	let round = 0;
	async function reload() {
		const mine = ++round;
		const before = loaded;
		const fresh = await listConversations(listFilter(data));
		// Overtaken by a later refresh, or the filters changed meanwhile.
		if (mine !== round || loaded !== before) return;
		conversations = data.unread ? { ...fresh, items: keepOpen(items, fresh.items, openId) } : fresh;
	}
	onMount(() => onInboxRefresh(reload));

	type Params = {
		widok?: View;
		stan?: StateParam;
		nieprzeczytane?: boolean;
		q?: string;
		strona?: number;
	};

	function href(change: Params): string {
		const p: Params = {
			widok: data.view,
			stan: data.state,
			nieprzeczytane: data.unread,
			q: data.q,
			...change
		};
		const q = new URLSearchParams();
		if (p.widok && p.widok !== 'moje') q.set('widok', p.widok);
		if (p.stan) q.set('stan', p.stan);
		if (p.nieprzeczytane) q.set('nieprzeczytane', '1');
		if (p.q) q.set('q', p.q);
		if (p.strona && p.strona > 1) q.set('strona', String(p.strona));
		return q.size > 0 ? `/skrzynka?${q}` : '/skrzynka';
	}

	const viewLabels: Record<View, string> = {
		moje: 'Moje',
		nieprzypisane: 'Do przypisania',
		wszystkie: 'Wszystkie'
	};
	const stateTabs: { value: StateParam | undefined; label: string }[] = [
		{ value: undefined, label: 'Bieżące' },
		{ value: 'zamkniete', label: 'Zamknięte' },
		{ value: 'archiwum', label: 'Archiwum' }
	];

	// New answers show up on their own while somebody looks at the inbox.
	$effect(() => {
		const timer = setInterval(() => {
			if (document.visibilityState === 'visible') void refreshInbox();
		}, 20_000);
		return () => clearInterval(timer);
	});

	// --- keyboard ------------------------------------------------------------

	let help = $state<ShortcutHelp | null>(null);
	let shortcuts = $state(true);
	$effect(() => {
		shortcuts = shortcutsEnabled();
	});

	/** The conversation a key acts on: the focused row, else the open thread. */
	function current(): ConversationSummary | undefined {
		const row = document.activeElement?.closest('.threads li');
		return (
			(row && items.find((c) => row.contains(rowOf(c.id)))) ||
			items.find((c) => c.id === openId) ||
			// Open but not in the list: another page or filter.
			(openId ? (page.data.thread as ConversationSummary | undefined) : undefined)
		);
	}

	function move(step: 1 | -1) {
		const at = items.findIndex((c) => c.id === current()?.id);
		const to = at === -1 ? (step === 1 ? 0 : items.length - 1) : at + step;
		const target = items[to];
		if (!target) return;
		const row = rowOf(target.id);
		// On a narrow screen an open thread hides the list, so the thread itself moves.
		if (row?.offsetParent) row.focus();
		else void goto(threadHref(target.id));
	}

	async function reply() {
		const c = current();
		if (!c) return;
		if (c.id !== openId) {
			await goto(threadHref(c.id), { noScroll: true });
			await tick();
		}
		document.getElementById('reply')?.focus();
	}

	function onKey(e: KeyboardEvent) {
		if (e.defaultPrevented || document.querySelector('dialog[open]')) return;
		if (isTyping(e.target)) {
			if (e.key === 'Escape') (e.target as HTMLElement).blur();
			return;
		}
		const command = shortcuts ? commandFor(e) : null;
		// Holding j or k runs along the list; anything else happens once.
		if (!command || (e.repeat && command !== 'down' && command !== 'up')) return;
		e.preventDefault();
		const c = current();
		switch (command) {
			case 'down':
				return move(1);
			case 'up':
				return move(-1);
			case 'archive':
				return void (c && archive(c, items));
			case 'unread':
				return void (c && putBackUnread(c));
			case 'reply':
				return void reply();
			case 'undo': {
				const last = toasts.items.findLast((t) => t.action);
				if (!last) return;
				toasts.dismiss(last.id);
				return last.action?.run();
			}
			case 'search':
				if (openId && !document.getElementById('szukaj')?.offsetParent) {
					return void goto(listHref()).then(() => document.getElementById('szukaj')?.focus());
				}
				return document.getElementById('szukaj')?.focus();
			case 'compose':
				return void goto('/wiadomosci');
			case 'back':
				return void (openId && goto(listHref(), { noScroll: true }));
			case 'help':
				return help?.open();
		}
	}
</script>

<svelte:window onkeydown={onKey} />

<ShortcutHelp
	bind:this={help}
	enabled={shortcuts}
	onToggle={(on) => {
		shortcuts = on;
		setShortcutsEnabled(on);
	}}
/>

<div class="inbox" class:reading={openId !== null}>
	<section class="list" aria-label="Lista rozmów">
		<div class="list-head">
			<svelte:element this={openId ? 'p' : 'h1'} class="title">Skrzynka</svelte:element>
			<button
				type="button"
				class="ghost small icon-only"
				title="Skróty klawiszowe (?)"
				aria-label="Skróty klawiszowe"
				onclick={() => help?.open()}><Icon name="keyboard" /></button
			>
			<a class="button primary small" href="/wiadomosci"><Icon name="pencil" /> Napisz</a>
		</div>

		{#if data.isAdmin}
			<nav class="tabs" aria-label="Czyje rozmowy">
				{#each Object.keys(viewLabels) as View[] as v (v)}
					<a
						href={href({ widok: v, strona: 1 })}
						aria-current={data.view === v ? 'page' : undefined}>{viewLabels[v]}</a
					>
				{/each}
			</nav>
		{/if}

		<form class="filters" method="GET" action="/skrzynka" data-sveltekit-keepfocus>
			{#if data.view !== 'moje'}<input type="hidden" name="widok" value={data.view} />{/if}
			{#if data.state}<input type="hidden" name="stan" value={data.state} />{/if}
			<label class="grow">
				<span class="visually-hidden">Szukaj</span>
				<span class="search-field">
					<Icon name="search" />
					<input
						id="szukaj"
						type="search"
						name="q"
						value={data.q}
						maxlength="100"
						placeholder={data.isAdmin
							? 'Szukaj: nazwisko albo adres nadawcy'
							: 'Szukaj: imię lub nazwisko'}
					/>
				</span>
			</label>
			<label class="check">
				<input
					type="checkbox"
					name="nieprzeczytane"
					value="1"
					checked={data.unread}
					onchange={(e) => e.currentTarget.form?.requestSubmit()}
				/>
				tylko nieprzeczytane
			</label>
			<button type="submit" class="visually-hidden">Szukaj</button>
		</form>

		<nav class="tabs small" aria-label="Stan rozmów">
			{#each stateTabs as tab (tab.label)}
				<a
					href={href({ stan: tab.value, strona: 1 })}
					aria-current={data.state === tab.value ? 'page' : undefined}>{tab.label}</a
				>
			{/each}
		</nav>

		{#if !conversations}
			<p class="error" role="alert">Nie udało się wczytać skrzynki. Odśwież stronę.</p>
		{:else if items.length === 0}
			<div class="empty">
				<Icon name="inbox" size={24} />
				{#if data.q || data.unread || data.state}
					<p>Nic nie pasuje do filtrów.</p>
					<a
						class="button"
						href={href({ q: '', nieprzeczytane: false, stan: undefined, strona: 1 })}
						>Wyczyść filtry</a
					>
				{:else if data.view === 'nieprzypisane'}
					<p>Nie ma odpowiedzi czekających na przypisanie.</p>
				{:else}
					<p>Nikt jeszcze nie odpowiedział. Odpowiedzi na Twoje wiadomości pojawią się tutaj.</p>
				{/if}
			</div>
		{:else}
			<ul class="threads">
				{#each items as c (c.id)}
					<li class:unread={c.unread}>
						<a
							id="rozmowa-{c.id}"
							href={threadHref(c.id)}
							data-sveltekit-noscroll
							aria-current={c.id === openId ? 'true' : undefined}
						>
							<span class="who">
								{#if c.unread}<span class="dot" aria-hidden="true"></span><span
										class="visually-hidden">Nieprzeczytana:</span
									>{/if}
								<strong>{personText(c)}</strong>
								{#if c.lastInboundChannel}
									<span
										class="chan"
										title="Ostatnia odpowiedź: {channelLabels[c.lastInboundChannel]}"
									>
										<Icon name={c.lastInboundChannel === 'sms' ? 'smartphone' : 'mail'} size={14} />
									</span>
								{/if}
								{#if c.smsOptedOut}<span class="tag">wypisany z SMS</span>{/if}
								{#if c.state !== 'open'}<span class="tag">{stateLabels[c.state]}</span>{/if}
							</span>
							<time datetime={c.lastMessageAt} title={dateTimeText(c.lastMessageAt)}
								>{shortDateText(c.lastMessageAt)}</time
							>
							<span class="preview">{previewText(c)}</span>
							{#if data.view !== 'moje'}
								<span class="owner"
									>{c.ownerName ?? 'nieprzypisana'}{c.autoAssigned ? ' (automatycznie)' : ''}</span
								>
							{/if}
						</a>
						<span class="row-actions">
							{#if !c.unread && c.lastInboundAt}
								<button
									type="button"
									class="ghost small icon-only"
									title="Oznacz jako nieprzeczytaną"
									aria-label="Oznacz jako nieprzeczytaną: {personText(c)}"
									onclick={() => putBackUnread(c)}><Icon name="mail-dot" /></button
								>
							{/if}
							{#if c.state !== 'archived'}
								<button
									type="button"
									class="ghost small icon-only"
									title="Do archiwum"
									aria-label="Do archiwum: {personText(c)}"
									onclick={() => archive(c, items)}><Icon name="archive" /></button
								>
							{/if}
						</span>
					</li>
				{/each}
			</ul>

			{#if pages > 1}
				<nav class="pager" aria-label="Strony skrzynki">
					{#if data.page > 1}
						<a href={href({ strona: data.page - 1 })}><Icon name="chevron-left" /> Nowsze</a>
					{:else}
						<span class="spacer"></span>
					{/if}
					<span>Strona {data.page} z {pages}</span>
					{#if data.page < pages}
						<a href={href({ strona: data.page + 1 })}>Starsze <Icon name="chevron-right" /></a>
					{:else}
						<span class="spacer"></span>
					{/if}
				</nav>
			{/if}
		{/if}
	</section>

	<section class="reader" aria-label="Rozmowa">
		{@render children()}
	</section>
</div>

<style>
	.inbox {
		display: grid;
		grid-template-columns: minmax(18rem, 24rem) minmax(0, 1fr);
		gap: var(--space-5);
		align-items: start;
	}
	.list {
		position: sticky;
		top: calc(var(--header-height) + var(--space-4));
		max-height: calc(100vh - var(--header-height) - var(--space-6));
		overflow-y: auto;
		/* Room for focus rings, which the scroll box would cut off. */
		margin: -0.25rem;
		padding: 0.25rem;
	}
	.list-head {
		display: flex;
		align-items: center;
		gap: var(--space-2);
	}
	.title {
		flex: 1;
		margin: 0;
		font-size: var(--text-xl);
		font-weight: 600;
	}
	.reader {
		min-width: 0;
	}
	.list .tabs,
	.list .filters {
		margin: var(--space-3) 0;
	}
	.grow {
		flex: 1 1 100%;
	}
	.filters .check {
		flex-direction: row;
		align-items: center;
		gap: var(--space-2);
	}
	.threads {
		list-style: none;
		margin: 0;
		padding: 0;
		border: 1px solid var(--color-border);
		border-radius: var(--radius-lg);
		background: var(--color-surface);
		overflow: hidden;
	}
	.threads li {
		position: relative;
	}
	.threads li + li {
		border-top: 1px solid var(--color-border);
	}
	.threads a {
		display: grid;
		grid-template-columns: minmax(0, 1fr) auto;
		gap: var(--space-1) var(--space-3);
		padding: var(--space-3) var(--space-4);
		color: inherit;
		text-decoration: none;
	}
	.threads a:hover {
		background: var(--color-surface-hover);
	}
	.threads a:focus-visible {
		outline-offset: -2px;
	}
	.threads a[aria-current] {
		background: var(--color-primary-soft);
		box-shadow: inset 3px 0 0 var(--color-primary);
	}
	.who {
		display: flex;
		align-items: center;
		flex-wrap: wrap;
		gap: var(--space-1) var(--space-2);
		min-width: 0;
	}
	.who strong {
		font-weight: 500;
		overflow-wrap: anywhere;
	}
	.unread .who strong {
		font-weight: 700;
	}
	.dot {
		width: 0.5rem;
		height: 0.5rem;
		border-radius: 50%;
		background: var(--color-primary);
	}
	.chan {
		display: inline-flex;
		color: var(--color-text-muted);
	}
	.tag {
		font-size: var(--text-xs);
		color: var(--color-text-muted);
		border: 1px solid var(--color-border);
		border-radius: 999px;
		padding: 0 var(--space-2);
	}
	.preview,
	.owner {
		grid-column: 1 / -1;
		color: var(--color-text-muted);
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}
	.unread .preview {
		color: var(--color-text);
	}
	time,
	.owner {
		color: var(--color-text-muted);
		font-size: var(--text-sm);
	}
	time {
		white-space: nowrap;
	}
	.row-actions {
		position: absolute;
		right: var(--space-2);
		bottom: var(--space-2);
		display: flex;
		gap: var(--space-1);
		border-radius: var(--radius);
		background: var(--color-surface-hover);
		opacity: 0;
		pointer-events: none;
	}
	li:hover .row-actions,
	li:focus-within .row-actions {
		opacity: 1;
		pointer-events: auto;
	}
	/* No hover on a touch screen: the same actions are in the open thread. */
	@media (hover: none) {
		.row-actions {
			display: none;
		}
	}
	/* On the right, a toast with "Cofnij" would cover the send button. */
	@media (min-width: 60.01rem) {
		:global(body:has(.inbox) .toaster) {
			right: auto;
			left: var(--space-4);
		}
	}
	.pager .spacer {
		width: 5rem;
	}
	/* One pane at a time: the list, or the thread with a link back. */
	@media (max-width: 60rem) {
		.inbox {
			grid-template-columns: minmax(0, 1fr);
		}
		.list {
			position: static;
			max-height: none;
		}
		.reading .list,
		.inbox:not(.reading) .reader {
			display: none;
		}
	}
</style>
