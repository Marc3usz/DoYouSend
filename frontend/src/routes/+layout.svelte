<script lang="ts">
	import '../app.css';
	import { onMount } from 'svelte';
	import { afterNavigate } from '$app/navigation';
	import { navigating, page } from '$app/state';
	import ConfirmDialog from '$lib/components/ConfirmDialog.svelte';
	import Icon, { type IconName } from '$lib/components/Icon.svelte';
	import ThemeToggle from '$lib/components/ThemeToggle.svelte';
	import Toaster from '$lib/components/Toaster.svelte';
	import { navLinks, roleLabels } from '$lib/access';
	import { unreadCount } from '$lib/api/conversations';
	import { onInboxRefresh } from '$lib/inbox/refresh';
	import type { LayoutProps } from './$types';
	import { hasDrafts, keepDraftsOf } from './skrzynka/[id]/drafts.svelte';

	let { data, children }: LayoutProps = $props();

	const icons: Record<string, IconName> = {
		'/wiadomosci': 'send',
		'/skrzynka': 'inbox',
		'/historia': 'history',
		'/odbiorcy': 'users',
		'/grupy': 'layers',
		'/admin/nadawcy': 'at-sign',
		'/admin': 'dashboard'
	};

	const links = $derived(navLinks(data.user));
	const matches = (href: string) =>
		page.url.pathname === href || page.url.pathname.startsWith(`${href}/`);
	// Only the most specific link is current: /admin/nadawcy, not also /admin.
	const currentHref = $derived(
		[...links.map((l) => l.href), '/konto'].filter(matches).sort((a, b) => b.length - a.length)[0]
	);
	const isCurrent = (href: string) => href === currentHref;

	const initials = $derived(
		(data.user?.fullName ?? '')
			.split(/\s+/)
			.filter(Boolean)
			.slice(0, 2)
			.map((w) => w[0]?.toUpperCase() ?? '')
			.join('')
	);

	// Unread answers: from the page load, then checked every minute while the
	// tab is visible, so a new answer shows without a reload.
	let unread = $derived(data.unread ?? 0);
	$effect(() => {
		if (!data.user) return;
		const timer = setInterval(() => {
			// On a failure the last number stays; the next tick tries again.
			if (document.visibilityState === 'visible') void countUnread().catch(() => {});
		}, 60_000);
		return () => clearInterval(timer);
	});
	async function countUnread() {
		unread = await unreadCount();
	}
	onMount(() => onInboxRefresh(countUnread));

	// Unsent replies wait in memory (skrzynka/[id]/drafts), for their author only.
	$effect(() => {
		if (data.user) keepDraftsOf(data.user.id);
	});

	// The menu on narrow screens; closes itself after every navigation.
	let menuOpen = $state(false);
	afterNavigate(() => (menuOpen = false));

	// The loading bar shows only for navigations that take a moment, so quick
	// ones do not flash.
	let slow = $state(false);
	$effect(() => {
		if (!navigating.to) {
			slow = false;
			return;
		}
		const timer = setTimeout(() => (slow = true), 150);
		return () => clearTimeout(timer);
	});
</script>

<svelte:window
	onkeydown={(e) => e.key === 'Escape' && (menuOpen = false)}
	onbeforeunload={(e) => hasDrafts() && e.preventDefault()}
/>

<a class="skip" href="#main">Przejdź do treści</a>

<div class="progress" class:active={slow} aria-hidden="true"></div>

<header class="site">
	<div class="bar">
		<a class="brand" href="/" aria-label="DoYouSend — strona główna">
			<span class="logo" aria-hidden="true">
				<svg
					viewBox="0 0 24 24"
					width="16"
					height="16"
					fill="none"
					stroke="currentColor"
					stroke-width="2"
					stroke-linecap="round"
					stroke-linejoin="round"
					><rect width="20" height="16" x="2" y="4" rx="2" /><path
						d="m22 7-8.97 5.7a1.94 1.94 0 0 1-2.06 0L2 7"
					/></svg
				>
			</span>
			<span class="name">DoYouSend</span>
		</a>

		{#if data.user}
			<nav id="main-nav" class:open={menuOpen} aria-label="Główna nawigacja">
				{#each links as link (link.href)}
					<a
						href={link.href}
						class:compose={link.href === '/wiadomosci'}
						aria-current={isCurrent(link.href) ? 'page' : undefined}
					>
						<Icon name={icons[link.href] ?? 'chevron-right'} />
						<span>{link.label}</span>
						{#if link.href === '/skrzynka' && unread > 0}
							<span class="count" title="Nieprzeczytane odpowiedzi"
								>{unread > 99 ? '99+' : unread}<span class="visually-hidden">
									nieprzeczytanych</span
								></span
							>
						{/if}
					</a>
				{/each}
			</nav>

			<div class="account">
				<a
					class="me"
					href="/konto"
					aria-current={isCurrent('/konto') ? 'page' : undefined}
					title="Moje konto: hasło i adresy nadawcy"
				>
					<span class="avatar" aria-hidden="true">{initials}</span>
					<span class="who">
						<span class="full">{data.user.fullName}</span>
						<small>{roleLabels[data.user.role]}</small>
					</span>
					<span class="visually-hidden">— Moje konto</span>
				</a>
				<ThemeToggle />
				<form method="POST" action="/logout">
					<button type="submit" class="ghost small logout" title="Wyloguj">
						<Icon name="log-out" />
						<span class="logout-text">Wyloguj</span>
					</button>
				</form>
				<button
					type="button"
					class="ghost icon-only menu-toggle"
					aria-expanded={menuOpen}
					aria-controls="main-nav"
					onclick={() => (menuOpen = !menuOpen)}
				>
					<Icon name={menuOpen ? 'x' : 'menu'} size={20} />
					<span class="visually-hidden">{menuOpen ? 'Zamknij menu' : 'Menu'}</span>
				</button>
			</div>
		{:else}
			<span class="tagline">komunikaty szkoły e-mailem i SMS-em</span>
			<div class="account">
				<ThemeToggle />
			</div>
		{/if}
	</div>
</header>

<main id="main" tabindex="-1">
	{@render children()}
</main>

<ConfirmDialog />
<Toaster />

<style>
	.skip {
		position: absolute;
		left: var(--space-4);
		top: -3rem;
		z-index: 60;
		padding: var(--space-2) var(--space-4);
		border-radius: var(--radius);
		background: var(--color-surface);
		box-shadow: var(--shadow);
	}
	.skip:focus {
		top: var(--space-2);
	}

	.progress {
		position: fixed;
		inset: 0 0 auto;
		height: 2px;
		z-index: 40;
		background: var(--color-primary);
		transform-origin: left;
		transform: scaleX(0);
		opacity: 0;
		pointer-events: none;
		transition:
			opacity var(--dur) var(--ease),
			transform var(--dur) var(--ease);
	}
	.progress.active {
		opacity: 1;
		animation: progress 8s cubic-bezier(0.1, 0.6, 0.2, 1) forwards;
	}
	@keyframes progress {
		from {
			transform: scaleX(0.05);
		}
		to {
			transform: scaleX(0.9);
		}
	}

	header.site {
		position: sticky;
		top: 0;
		z-index: 30;
		background: color-mix(in srgb, var(--color-surface) 92%, transparent);
		backdrop-filter: saturate(1.2) blur(8px);
		border-bottom: 1px solid var(--color-border);
	}
	.bar {
		display: flex;
		align-items: center;
		gap: var(--space-5);
		min-height: var(--header-height);
		max-width: var(--content-width);
		margin: 0 auto;
		padding: 0 var(--space-5);
		/* The bar is capped at the content width, so what fits depends on the bar,
		   not on the window: the rules below are container queries. */
		container: bar / inline-size;
	}
	.brand {
		display: inline-flex;
		align-items: center;
		gap: var(--space-2);
		color: var(--color-text);
		text-decoration: none;
		font-weight: 600;
		font-size: var(--text-base);
		flex: none;
	}
	.brand:hover {
		color: var(--color-text);
	}
	.logo {
		display: grid;
		place-items: center;
		width: 1.75rem;
		height: 1.75rem;
		border-radius: var(--radius);
		background: var(--color-primary);
		color: var(--color-on-primary);
	}
	.tagline {
		color: var(--color-text-muted);
		font-size: var(--text-sm);
	}

	nav {
		display: flex;
		align-items: center;
		gap: var(--space-1);
		/* Never squeezed under the account buttons; below the room it needs, it
		   folds into the menu instead. */
		flex: none;
	}
	nav a {
		display: inline-flex;
		align-items: center;
		gap: var(--space-2);
		min-height: 2.25rem;
		padding: 0 var(--space-3);
		border-radius: var(--radius);
		color: var(--color-text-muted);
		font-size: 0.9375rem;
		font-weight: 500;
		text-decoration: none;
		white-space: nowrap;
		transition:
			background-color var(--dur-fast) var(--ease),
			color var(--dur-fast) var(--ease);
	}
	nav a:hover {
		background: var(--color-surface-hover);
		color: var(--color-text);
	}
	nav a[aria-current='page'] {
		background: var(--color-surface-muted);
		color: var(--color-text);
		box-shadow: inset 0 0 0 1px var(--color-border);
	}
	nav a[aria-current='page'] :global(svg) {
		color: var(--color-primary);
	}
	nav .count {
		display: inline-grid;
		place-items: center;
		min-width: 1.25rem;
		height: 1.25rem;
		padding: 0 0.3rem;
		border-radius: 999px;
		background: var(--color-primary);
		color: var(--color-on-primary, #fff);
		font-size: var(--text-xs);
		font-weight: 600;
		line-height: 1;
	}
	/* Writing a message is the main job: its link reads as the one action. */
	nav a.compose {
		color: var(--color-primary);
	}
	nav a.compose[aria-current='page'] {
		background: var(--color-primary-soft);
		box-shadow: inset 0 0 0 1px var(--color-primary-border);
	}

	.account {
		margin-left: auto;
		display: flex;
		align-items: center;
		gap: var(--space-1);
		flex: none;
	}
	.me {
		display: inline-flex;
		align-items: center;
		gap: var(--space-2);
		min-height: 2.25rem;
		padding: 0 var(--space-2) 0 var(--space-1);
		border-radius: var(--radius);
		color: var(--color-text);
		text-decoration: none;
		transition: background-color var(--dur-fast) var(--ease);
	}
	.me:hover,
	.me[aria-current='page'] {
		background: var(--color-surface-hover);
		color: var(--color-text);
	}
	.avatar {
		display: grid;
		place-items: center;
		width: 1.75rem;
		height: 1.75rem;
		border-radius: 50%;
		background: var(--color-surface-sunken);
		border: 1px solid var(--color-border);
		color: var(--color-text-muted);
		font-size: var(--text-xs);
		font-weight: 600;
		letter-spacing: 0.02em;
	}
	.who {
		display: flex;
		flex-direction: column;
		line-height: 1.2;
	}
	.full {
		font-size: var(--text-sm);
		font-weight: 500;
		max-width: 12rem;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}
	.who small {
		font-size: var(--text-xs);
		color: var(--color-text-muted);
	}
	.menu-toggle {
		display: none;
	}

	main {
		max-width: var(--content-width);
		margin: 0 auto;
		padding: var(--space-6) var(--space-5) var(--space-7);
		outline: none;
		animation: rise-in var(--dur-slow) var(--ease);
	}

	/* The account shows the name only when the whole bar has room for it. */
	@container bar (max-width: 82rem) {
		.who,
		.logout-text {
			display: none;
		}
		.me {
			padding: 0 var(--space-1);
		}
	}

	/* Not enough room for every link: they fold into a menu under the bar. */
	@container bar (max-width: 70rem) {
		.menu-toggle {
			display: inline-flex;
		}
		nav {
			display: none;
			position: absolute;
			top: 100%;
			left: 0;
			right: 0;
			flex-direction: column;
			align-items: stretch;
			gap: var(--space-1);
			padding: var(--space-2) var(--space-4) var(--space-4);
			background: var(--color-surface);
			border-bottom: 1px solid var(--color-border);
			box-shadow: var(--shadow);
		}
		nav.open {
			display: flex;
			animation: menu-in var(--dur) var(--ease);
		}
		nav a {
			min-height: 2.75rem;
		}
	}
	@keyframes menu-in {
		from {
			opacity: 0;
			transform: translateY(-4px);
		}
	}

	@media (max-width: 40rem) {
		.bar {
			padding: 0 var(--space-4);
		}
		main {
			padding: var(--space-5) var(--space-4) var(--space-6);
		}
		.tagline {
			display: none;
		}
	}
</style>
