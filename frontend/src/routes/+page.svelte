<script lang="ts">
	import Icon, { type IconName } from '$lib/components/Icon.svelte';
	import type { PageProps } from './$types';

	let { data }: PageProps = $props();

	const isAdmin = $derived(data.user?.role === 'admin');

	type Tile = { href: string; icon: IconName; title: string; text: string };
	const adminTiles: Tile[] = [
		{
			href: '/grupy',
			icon: 'layers',
			title: 'Grupy',
			text: 'Klasy, wszyscy rodzice, wszyscy uczniowie i grupy własne do wysyłki'
		},
		{
			href: '/admin',
			icon: 'dashboard',
			title: 'Panel administratora',
			text: 'Konta, ustawienia wysyłki, koszty SMS i dziennik zdarzeń'
		}
	];
</script>

<svelte:head>
	<title>DoYouSend</title>
</svelte:head>

<h1>Dzień dobry{data.user ? `, ${data.user.fullName}` : ''}</h1>
<p class="lead">
	Jedna treść trafia do wybranych osób e-mailem i SMS-em, wszędzie dokładnie taka sama.
</p>

<section class="start card" aria-labelledby="start-title">
	<div class="start-text">
		<h2 id="start-title">Napisz komunikat</h2>
		<p>
			Wybierz klasy lub grupy, wpisz treść i sprawdź przed wysłaniem, ile SMS-ów to będzie i ile
			kosztuje.
		</p>
		<a class="button primary" href="/wiadomosci"><Icon name="send" /> Nowa wiadomość</a>
	</div>

	<!-- The idea of the product in one picture: the same words in an e-mail and in an SMS. -->
	<div class="pair" aria-hidden="true">
		<div class="mail">
			<div class="mail-head">
				<Icon name="mail" size={14} />
				<span>Zebranie z rodzicami</span>
			</div>
			<p>Zebranie z rodzicami klasy 3A odbędzie się w czwartek o 17:30 w sali 12.</p>
		</div>
		<div class="phone">
			<div class="phone-head"><Icon name="smartphone" size={14} /> SMS</div>
			<p class="bubble">Zebranie z rodzicami klasy 3A odbędzie się w czwartek o 17:30 w sali 12.</p>
		</div>
	</div>
</section>

<ul class="tiles">
	<li>
		<a href="/historia">
			<span class="tile-icon"><Icon name="history" size={18} /></span>
			<span class="tile-body">
				<strong>Historia wysyłek</strong>
				<span>Do kogo wiadomość dotarła, a u kogo był błąd. Ponowienie i kopia komunikatu</span>
			</span>
			<Icon name="chevron-right" class="tile-go" />
		</a>
	</li>
	{#if isAdmin}
		<li>
			<a href="/odbiorcy">
				<span class="tile-icon"><Icon name="users" size={18} /></span>
				<span class="tile-body">
					<strong>Odbiorcy</strong>
					<span>Rodzice i uczniowie, ich e-maile i telefony, import z pliku albo z Notion</span>
					{#if data.counts}
						<span class="facts">
							<span class="fact">{data.counts.total} w bazie</span>
							{#if data.counts.noEmail + data.counts.noPhone > 0}
								<span class="badge warning">
									bez e-maila: {data.counts.noEmail}, bez telefonu: {data.counts.noPhone}
								</span>
							{:else if data.counts.total > 0}
								<span class="badge success">komplet danych</span>
							{/if}
						</span>
					{/if}
				</span>
				<Icon name="chevron-right" class="tile-go" />
			</a>
		</li>
		{#each adminTiles as tile (tile.href)}
			<li>
				<a href={tile.href}>
					<span class="tile-icon"><Icon name={tile.icon} size={18} /></span>
					<span class="tile-body">
						<strong>{tile.title}</strong>
						<span>{tile.text}</span>
					</span>
					<Icon name="chevron-right" class="tile-go" />
				</a>
			</li>
		{/each}
	{/if}
</ul>

<style>
	.start {
		display: grid;
		grid-template-columns: minmax(0, 1fr) minmax(0, 1.1fr);
		align-items: center;
		gap: var(--space-6);
		padding: var(--space-6);
		margin: var(--space-5) 0 var(--space-5);
	}
	.start h2 {
		margin: 0 0 var(--space-2);
		font-size: var(--text-xl);
	}
	.start-text p {
		color: var(--color-text-muted);
		margin-bottom: var(--space-5);
		max-width: 28rem;
	}

	/* The moment: one sentence, two channels. */
	.pair {
		position: relative;
		display: grid;
		grid-template-columns: 1fr auto;
		align-items: end;
		gap: var(--space-4);
		padding: var(--space-5);
		border-radius: var(--radius-lg);
		background: var(--color-surface-sunken);
		border: 1px solid var(--color-border);
		overflow: hidden;
	}
	.mail {
		align-self: start;
		padding: var(--space-4);
		background: var(--color-surface);
		border: 1px solid var(--color-border);
		border-radius: var(--radius);
		box-shadow: var(--shadow);
		font-size: var(--text-sm);
	}
	.mail-head {
		display: flex;
		align-items: center;
		gap: var(--space-2);
		padding-bottom: var(--space-2);
		margin-bottom: var(--space-2);
		border-bottom: 1px solid var(--color-border);
		color: var(--color-text-muted);
		font-weight: 500;
	}
	.mail p {
		margin: 0;
	}
	.phone {
		width: 11rem;
		margin-bottom: calc(-1 * var(--space-6));
		padding: var(--space-3) var(--space-3) var(--space-5);
		background: var(--color-surface);
		border: 1px solid var(--color-border-strong);
		border-radius: 20px 20px 0 0;
		border-bottom: 0;
		box-shadow: var(--shadow);
	}
	.phone-head {
		display: flex;
		align-items: center;
		justify-content: center;
		gap: var(--space-1);
		margin-bottom: var(--space-3);
		color: var(--color-text-faint);
		font-size: var(--text-xs);
	}
	.bubble {
		margin: 0;
		padding: var(--space-2) var(--space-3);
		border-radius: 14px 14px 14px 4px;
		background: var(--color-surface-muted);
		border: 1px solid var(--color-border);
		font-size: var(--text-xs);
		line-height: 1.45;
	}
	.tiles {
		list-style: none;
		padding: 0;
		margin: 0;
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(17rem, 1fr));
		gap: var(--space-3);
	}
	.tiles a {
		display: flex;
		align-items: flex-start;
		gap: var(--space-3);
		height: 100%;
		padding: var(--space-4) var(--space-4) var(--space-4) var(--space-4);
		background: var(--color-surface);
		border: 1px solid var(--color-border);
		border-radius: var(--radius-lg);
		color: inherit;
		text-decoration: none;
		transition:
			border-color var(--dur-fast) var(--ease),
			background-color var(--dur-fast) var(--ease);
	}
	.tiles a:hover {
		border-color: var(--color-border-strong);
		background: var(--color-surface-hover);
	}
	.tile-icon {
		display: grid;
		place-items: center;
		width: 2.25rem;
		height: 2.25rem;
		flex: none;
		border-radius: var(--radius);
		background: var(--color-surface-muted);
		border: 1px solid var(--color-border);
		color: var(--color-text-muted);
	}
	.tile-body {
		display: flex;
		flex-direction: column;
		gap: var(--space-1);
		flex: 1;
		min-width: 0;
	}
	.tile-body > span {
		color: var(--color-text-muted);
		font-size: var(--text-sm);
	}
	.tiles :global(.tile-go) {
		margin-top: var(--space-2);
		color: var(--color-text-faint);
		transition: transform var(--dur-fast) var(--ease);
	}
	.tiles a:hover :global(.tile-go) {
		transform: translateX(2px);
		color: var(--color-text-muted);
	}
	.facts {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: var(--space-2);
		margin-top: var(--space-1);
	}
	.fact {
		font-variant-numeric: tabular-nums;
	}

	@media (max-width: 48rem) {
		.start {
			grid-template-columns: minmax(0, 1fr);
			padding: var(--space-5);
		}
		.pair {
			grid-template-columns: minmax(0, 1fr);
		}
		.phone {
			justify-self: end;
			width: 12rem;
		}
	}
</style>
