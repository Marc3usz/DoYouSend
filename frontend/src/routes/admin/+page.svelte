<script lang="ts">
	import type { PageProps } from './$types';
	import Icon from '$lib/components/Icon.svelte';
	import { plural } from '$lib/format/text';
	import {
		actionText,
		actorText,
		creditsText,
		dateTimeText,
		detailsText,
		entityHref,
		LOW_EMAIL_CREDITS_THRESHOLD,
		LOW_POINTS_THRESHOLD,
		plnText,
		pointsText,
		setupChecks
	} from './format';

	let { data }: PageProps = $props();

	const activeUsers = $derived(data.users?.filter((u) => !u.disabled) ?? []);
	const admins = $derived(activeUsers.filter((u) => u.role === 'admin').length);
	const checks = $derived(data.config ? setupChecks(data.config) : []);
	const smsTest = $derived(data.config?.sms.provider === 'fake');
	const lowPoints = $derived(
		!!data.profile && !smsTest && data.profile.points < LOW_POINTS_THRESHOLD
	);
	const emailTest = $derived(
		data.emailProfile?.provider === 'mailpit' || data.config?.email.provider === 'mailpit'
	);
	const lowCredits = $derived(
		data.emailProfile?.remainCredits !== undefined &&
			data.emailProfile.remainCredits < LOW_EMAIL_CREDITS_THRESHOLD
	);
</script>

<svelte:head>
	<title>Panel administratora — DoYouSend</title>
</svelte:head>

<div class="page-head">
	<div>
		<h1>Panel administratora</h1>
		<p class="lead">Wysyłki w wybranym miesiącu, stan kont u operatorów i konfiguracja</p>
	</div>
	<nav class="months" aria-label="Miesiąc statystyk">
		<a href="?miesiac={data.month.previous}" class="step" title="Poprzedni miesiąc">
			<Icon name="chevron-left" />
			<span class="visually-hidden">Poprzedni miesiąc</span>
		</a>
		<strong class="label">{data.month.label}</strong>
		{#if data.month.next}
			<a href="?miesiac={data.month.next}" class="step" title="Następny miesiąc">
				<Icon name="chevron-right" />
				<span class="visually-hidden">Następny miesiąc</span>
			</a>
		{:else}
			<span class="step off" aria-hidden="true"><Icon name="chevron-right" /></span>
		{/if}
		{#if data.month.next}
			<a href="/admin" class="today">Bieżący</a>
		{/if}
	</nav>
</div>

<div class="grid">
	<section class="card wide" aria-labelledby="sms-heading">
		<header class="card-head">
			<h2 id="sms-heading"><Icon name="smartphone" /> SMS-y</h2>
			<span class="hint">{data.month.label}</span>
		</header>
		{#if data.usage}
			<p class="big">{plnText(data.usage.billedCostMilli)}</p>
			<p class="sub">koszt wysłanych SMS-ów, naliczany przez operatora</p>
			{#if (data.usage.simulatedMessages ?? 0) > 0}
				<p class="sub">
					W tym {data.usage.simulatedMessages}
					{plural(data.usage.simulatedMessages ?? 0, 'SMS', 'SMS-y', 'SMS-ów')} w trybie testowym — nic
					nie wyszło do operatora, więc nie ma kosztu.
				</p>
			{/if}
			<dl class="stats">
				<div>
					<dt>Wiadomości (części)</dt>
					<dd>{data.usage.totalMessages} ({data.usage.totalParts})</dd>
				</div>
				<div>
					<dt>Doręczone</dt>
					<dd>{data.usage.deliveredMessages} ({data.usage.deliveredParts})</dd>
				</div>
				<div>
					<dt>Wysłane, bez raportu</dt>
					<dd>{data.usage.sentMessages} ({data.usage.sentParts})</dd>
				</div>
				<div>
					<dt>Nieudane</dt>
					<dd class:bad={data.usage.failedMessages > 0}>
						{data.usage.failedMessages} ({data.usage.failedParts})
					</dd>
				</div>
				<div>
					<dt>W trakcie</dt>
					<dd>{data.usage.inFlightMessages} ({data.usage.inFlightParts})</dd>
				</div>
				<div>
					<dt>Koszt zaplanowany</dt>
					<dd>{plnText(data.usage.plannedCostMilli)}</dd>
				</div>
				<div>
					<dt>Koszt doręczonych</dt>
					<dd>{plnText(data.usage.deliveredCostMilli)}</dd>
				</div>
				<div>
					<dt>Cena za część</dt>
					<dd>{plnText(data.usage.pricePerPartMilli)}</dd>
				</div>
			</dl>
		{:else}
			<p class="error" role="alert">Nie udało się wczytać statystyk SMS.</p>
		{/if}

		{#if data.profile}
			<div class="profile-box">
				<div class="profile-header">
					<strong>Stan konta SMS</strong>
					{#if smsTest}<span class="hint">tryb testowy</span>{/if}
					{#if lowPoints}
						<span class="badge warning" title="Niski stan konta bramki SMS — doładuj konto"
							><span class="dot"></span>Niski stan</span
						>
					{/if}
				</div>
				<dl class="pairs">
					<dt>Dostępne punkty</dt>
					<dd class:bad={lowPoints}>{pointsText(data.profile.points)}</dd>
					<dt>Konto / profil</dt>
					<dd>{data.profile.name} ({data.profile.userType})</dd>
				</dl>
			</div>
		{:else if data.config?.sms.provider === 'smsplanet' && !data.config?.dryRun}
			<p class="error" role="alert">Nie udało się wczytać stanu konta SMSPlanet.</p>
		{/if}
	</section>

	<section class="card" aria-labelledby="email-heading">
		<header class="card-head">
			<h2 id="email-heading"><Icon name="mail" /> E-maile</h2>
			<span class="hint">{data.month.label}</span>
		</header>
		{#if data.emailStats}
			<p class="big">{data.emailStats.totalMessages}</p>
			<p class="sub">wysłanych wiadomości e-mail w tym miesiącu</p>
			<dl class="pairs">
				<dt>Doręczone</dt>
				<dd>{data.emailStats.deliveredMessages}</dd>
				<dt>Wysłane</dt>
				<dd>{data.emailStats.sentMessages}</dd>
				<dt>Nieudane</dt>
				<dd class:bad={data.emailStats.failedMessages > 0}>{data.emailStats.failedMessages}</dd>
				<dt>W trakcie</dt>
				<dd>{data.emailStats.inFlightMessages}</dd>
			</dl>
		{:else}
			<p class="error" role="alert">Nie udało się wczytać statystyk e-mail.</p>
		{/if}

		{#if data.emailProfile}
			<div class="profile-box">
				<div class="profile-header">
					<strong
						>Stan konta {data.emailProfile.provider === 'sendgrid'
							? 'SendGrid'
							: data.emailProfile.provider}</strong
					>
					{#if emailTest}<span class="hint">tryb testowy</span>{/if}
					{#if lowCredits}
						<span class="badge warning" title="Niski limit kredytów SendGrid — sprawdź stan konta"
							><span class="dot"></span>Niski limit</span
						>
					{/if}
				</div>
				<dl class="pairs">
					{#if data.emailProfile.remainCredits !== undefined}
						<dt>Dostępne kredyty</dt>
						<dd class:bad={lowCredits}>
							{creditsText(data.emailProfile.remainCredits, data.emailProfile.totalCredits)}
						</dd>
					{/if}
					{#if data.emailProfile.usedCredits !== undefined}
						<dt>Wykorzystane</dt>
						<dd>{data.emailProfile.usedCredits}</dd>
					{/if}
					{#if data.emailProfile.resetFrequency}
						<dt>Odnowienie limitu</dt>
						<dd>
							{data.emailProfile.resetFrequency === 'day'
								? 'Codziennie'
								: data.emailProfile.resetFrequency}
							{#if data.emailProfile.nextReset}
								({data.emailProfile.nextReset})
							{/if}
						</dd>
					{/if}
					{#if data.emailProfile.provider === 'mailpit'}
						<dt>Tryb</dt>
						<dd>Lokalna skrzynka Mailpit, bez limitów</dd>
					{/if}
				</dl>
			</div>
		{:else if data.config?.email.provider === 'sendgrid' && !data.config?.dryRun}
			<p class="error" role="alert">Nie udało się wczytać stanu konta SendGrid.</p>
		{/if}
	</section>

	<section class="card" aria-labelledby="setup-heading">
		<header class="card-head">
			<h2 id="setup-heading"><Icon name="sliders" /> Konfiguracja wysyłki</h2>
		</header>
		{#if data.config}
			<ul class="checks">
				{#each checks as check (check.text)}
					<li class={check.ok ? 'ok' : 'warn'}>
						<Icon name={check.ok ? 'check-circle' : 'alert-triangle'} />
						<span>{check.text}</span>
					</li>
				{/each}
			</ul>
			<dl class="pairs">
				<dt>Nadawca e-mail</dt>
				<dd>{data.config.email.from}</dd>
				<dt>Nadawca SMS</dt>
				<dd>{data.config.sms.senderName}</dd>
			</dl>
			<ul class="links">
				<li>
					<a href="/admin/ustawienia">Ustawienia wysyłki <Icon name="arrow-right" size={14} /></a>
				</li>
				<li>
					<a href="/admin/nadawcy">Nadawcy e-maili <Icon name="arrow-right" size={14} /></a>
				</li>
				<li>
					<a href="/admin/zdarzenia"
						>Zdarzenia od operatorów <Icon name="arrow-right" size={14} /></a
					>
				</li>
			</ul>
			<p class="sub">Podłączenie prawdziwej bramki wymaga zgody opiekuna projektu.</p>
		{:else}
			<p class="error" role="alert">Nie udało się wczytać konfiguracji.</p>
		{/if}
	</section>

	<section class="card" aria-labelledby="users-heading">
		<header class="card-head">
			<h2 id="users-heading"><Icon name="user" /> Użytkownicy</h2>
		</header>
		{#if data.users}
			<p class="big">{activeUsers.length}</p>
			<p class="sub">
				aktywnych kont, w tym {admins}
				{admins === 1 ? 'administrator' : 'administratorów'}
			</p>
			<ul class="links">
				<li>
					<a href="/admin/uzytkownicy"
						>Zarządzaj użytkownikami <Icon name="arrow-right" size={14} /></a
					>
				</li>
			</ul>
		{:else}
			<p class="error" role="alert">Nie udało się wczytać listy użytkowników.</p>
		{/if}
	</section>

	<section class="card" aria-labelledby="data-heading">
		<header class="card-head">
			<h2 id="data-heading"><Icon name="users" /> Dane odbiorców</h2>
		</header>
		<ul class="links described">
			<li>
				<a href="/odbiorcy">Odbiorcy <Icon name="arrow-right" size={14} /></a>
				<span>lista, dodawanie i poprawianie danych</span>
			</li>
			<li>
				<a href="/odbiorcy/import">Import <Icon name="arrow-right" size={14} /></a>
				<span>z pliku CSV/XLSX albo z Notion</span>
			</li>
			<li>
				<a href="/grupy">Grupy <Icon name="arrow-right" size={14} /></a>
				<span>grupy własne i systemowe</span>
			</li>
		</ul>
	</section>
</div>

<section aria-labelledby="audit-heading">
	<div class="section-head">
		<h2 id="audit-heading">Ostatnie zdarzenia</h2>
		<a href="/admin/dziennik" class="button small"
			><Icon name="file-text" /> Cały dziennik zdarzeń</a
		>
	</div>
	{#if data.audit && data.audit.items.length > 0}
		<table>
			<thead>
				<tr><th scope="col">Kiedy</th><th scope="col">Kto</th><th scope="col">Co</th></tr>
			</thead>
			<tbody>
				{#each data.audit.items as entry (entry.id)}
					<tr>
						<td class="when">{dateTimeText(entry.createdAt)}</td>
						<td>{actorText(entry)}</td>
						<td>
							{#if entityHref(entry)}
								<a href={entityHref(entry)}>{actionText(entry.action)}</a>
							{:else}
								{actionText(entry.action)}
							{/if}
							{#if detailsText(entry)}<small class="details">{detailsText(entry)}</small>{/if}
						</td>
					</tr>
				{/each}
			</tbody>
		</table>
	{:else if data.audit}
		<div class="empty"><p>Brak zdarzeń</p></div>
	{:else}
		<p class="error" role="alert">Nie udało się wczytać dziennika.</p>
	{/if}
</section>

<style>
	.months {
		display: inline-flex;
		align-items: center;
		gap: var(--space-1);
		padding: var(--space-1);
		background: var(--color-surface-muted);
		border: 1px solid var(--color-border);
		border-radius: var(--radius);
	}
	.months .label {
		min-width: 9rem;
		text-align: center;
		font-weight: 500;
		font-size: var(--text-sm);
	}
	.step {
		display: grid;
		place-items: center;
		width: 2rem;
		height: 2rem;
		border-radius: var(--radius-sm);
		color: var(--color-text-muted);
		transition:
			background-color var(--dur-fast) var(--ease),
			color var(--dur-fast) var(--ease);
	}
	a.step:hover {
		background: var(--color-surface);
		color: var(--color-text);
	}
	.step.off {
		opacity: 0.35;
	}
	.today {
		padding: 0 var(--space-3);
		font-size: var(--text-sm);
		font-weight: 500;
		text-decoration: none;
	}

	.grid {
		display: grid;
		grid-template-columns: repeat(3, minmax(0, 1fr));
		gap: var(--space-4);
		margin-bottom: var(--space-6);
	}
	.wide {
		grid-column: span 2;
	}
	@media (max-width: 64rem) {
		.grid {
			grid-template-columns: repeat(2, minmax(0, 1fr));
		}
	}
	@media (max-width: 40rem) {
		.grid {
			grid-template-columns: minmax(0, 1fr);
		}
		.wide {
			grid-column: auto;
		}
	}
	.card {
		margin: 0;
		display: flex;
		flex-direction: column;
	}
	.card-head {
		display: flex;
		align-items: baseline;
		justify-content: space-between;
		gap: var(--space-2);
		margin-bottom: var(--space-3);
	}
	.card-head h2 {
		display: inline-flex;
		align-items: center;
		gap: var(--space-2);
		margin: 0;
		font-size: var(--text-base);
		font-weight: 500;
		color: var(--color-text-muted);
	}
	.big {
		font-size: var(--text-3xl);
		font-weight: 600;
		line-height: 1.1;
		letter-spacing: -0.02em;
		margin: 0;
		font-variant-numeric: tabular-nums;
	}
	.sub {
		color: var(--color-text-muted);
		font-size: var(--text-sm);
		margin: var(--space-1) 0 0;
	}
	.stats {
		display: grid;
		grid-template-columns: repeat(auto-fill, minmax(10rem, 1fr));
		gap: var(--space-3) var(--space-4);
		margin: var(--space-5) 0 0;
		padding-top: var(--space-4);
		border-top: 1px solid var(--color-border);
	}
	.stats dt {
		font-size: var(--text-xs);
		color: var(--color-text-muted);
	}
	.stats dd {
		margin: 0;
		font-weight: 500;
	}
	.pairs {
		display: grid;
		grid-template-columns: minmax(0, auto) minmax(0, auto);
		gap: var(--space-1) var(--space-4);
		margin: var(--space-4) 0 0;
		font-size: var(--text-sm);
	}
	.pairs dt {
		color: var(--color-text-muted);
	}
	.pairs dd {
		margin: 0;
		text-align: right;
		overflow-wrap: anywhere;
	}
	.bad {
		color: var(--color-danger);
	}
	.profile-box {
		margin-top: var(--space-4);
		padding-top: var(--space-4);
		border-top: 1px solid var(--color-border);
	}
	.profile-header {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: var(--space-2);
	}
	.profile-header .badge {
		margin-left: auto;
	}
	.profile-box .pairs {
		margin-top: var(--space-2);
	}
	.checks,
	.links {
		padding-left: 0;
		list-style: none;
		margin: 0;
	}
	.checks li {
		display: flex;
		gap: var(--space-2);
		margin: 0 0 var(--space-2);
		font-size: var(--text-sm);
	}
	.checks li :global(svg) {
		margin-top: 0.1875rem;
	}
	.checks .ok :global(svg) {
		color: var(--color-success);
	}
	.checks .warn {
		color: var(--color-warning);
	}
	.links {
		margin-top: auto;
		padding-top: var(--space-4);
	}
	.links li {
		margin: 0 0 var(--space-2);
	}
	.links a {
		display: inline-flex;
		align-items: center;
		gap: var(--space-1);
		font-weight: 500;
		text-decoration: none;
	}
	.links a:hover {
		text-decoration: underline;
	}
	.described {
		margin-top: 0;
		padding-top: 0;
	}
	.described li {
		display: flex;
		flex-direction: column;
		margin-bottom: var(--space-3);
	}
	.described span {
		color: var(--color-text-muted);
		font-size: var(--text-sm);
	}
	.section-head {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		justify-content: space-between;
		gap: var(--space-3);
		margin-bottom: var(--space-3);
	}
	.section-head h2 {
		margin: 0;
	}
	.when {
		white-space: nowrap;
		color: var(--color-text-muted);
	}
	.details {
		display: block;
		color: var(--color-text-muted);
	}
</style>
