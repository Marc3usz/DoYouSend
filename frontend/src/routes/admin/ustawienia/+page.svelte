<script lang="ts">
	import { untrack } from 'svelte';
	import { enhance } from '$app/forms';
	import { beforeNavigate, goto } from '$app/navigation';
	import type { SettingItem } from '$lib/api/admin';
	import Icon, { type IconName } from '$lib/components/Icon.svelte';
	import { askConfirm, toast } from '$lib/components/feedback.svelte';
	import type { PageProps } from './$types';
	import {
		CONFIRM_PHRASE,
		labelOf,
		layout,
		optionLabel,
		placedKeys,
		providerDescriptions,
		sourceLabels,
		turnsRealSendingOn
	} from './settings';

	let { data, form }: PageProps = $props();

	const settings = $derived(data.settings);
	const byKey = $derived(new Map((settings?.items ?? []).map((i) => [i.key, i])));
	const otherItems = $derived((settings?.items ?? []).filter((i) => !placedKeys.has(i.key)));

	const saveForm = $derived(form?.action === 'save' ? form : null);
	const testForm = $derived(form?.action === 'test' ? form : null);
	const fields: Record<string, string> = $derived(
		(saveForm && 'fields' in saveForm ? saveForm.fields : undefined) ?? {}
	);
	const kept: Record<string, string> = $derived(
		(saveForm && 'values' in saveForm ? saveForm.values : undefined) ?? {}
	);
	const needsConfirmation = $derived(
		!!saveForm && 'needsConfirmation' in saveForm && saveForm.needsConfirmation
	);
	const valueOf = (item: SettingItem) => kept[item.key] ?? item.value ?? '';
	const stored = (key: string) => {
		const item = byKey.get(key);
		return item ? valueOf(item) : '';
	};

	// The three choices that decide what else the page shows and whether saving
	// switches real sending on, plus the yes/no settings shown as switches (a
	// hidden input carries "true"/"false"). They start from the stored values and
	// start over after every successful save.
	const storedSwitches = () =>
		Object.fromEntries(
			(data.settings?.items ?? [])
				.filter((i) => i.kind === 'bool' && i.key !== 'dry_run')
				.map((i) => [i.key, valueOf(i) === 'true'])
		);
	let dryRun = $state(untrack(() => stored('dry_run') !== 'false'));
	let emailProvider = $state(untrack(() => stored('email_provider') || 'mailpit'));
	let smsProvider = $state(untrack(() => stored('sms_provider') || 'fake'));
	let switches = $state<Record<string, boolean>>(untrack(storedSwitches));
	function resetChoices() {
		dryRun = stored('dry_run') !== 'false';
		emailProvider = stored('email_provider') || 'mailpit';
		smsProvider = stored('sms_provider') || 'fake';
		switches = storedSwitches();
	}

	const providerIcons: Record<string, IconName> = {
		mailpit: 'inbox',
		sendgrid: 'send',
		fake: 'file-text',
		smsplanet: 'smartphone'
	};

	let formEl = $state<HTMLFormElement | null>(null);
	let saving = $state(false);
	// Unsaved edits: the save bar says so, and leaving the page asks first.
	let dirty = $state(false);
	// Set once the administrator typed the phrase, for the save that follows.
	let phraseConfirmed = false;

	const realSendingQuestion = {
		title: 'Włączyć prawdziwą wysyłkę?',
		message:
			'Po zapisaniu zatwierdzone komunikaty trafią naprawdę do rodziców i uczniów, a SMS-y kosztują. Wymaga to zgody opiekuna projektu. Wysyłki, które właśnie trwają, dokończą się z nowymi ustawieniami.',
		confirmLabel: 'Włącz prawdziwą wysyłkę',
		tone: 'danger' as const,
		requireText: CONFIRM_PHRASE
	};

	$effect(() => {
		if (saveForm && 'done' in saveForm && saveForm.done) {
			toast(saveForm.done);
			dirty = false;
			// Start again from what is stored now: a field reset to its default has a
			// new value, and the hidden inputs must not send the old one back.
			untrack(resetChoices);
		}
	});

	// The backend has the last word: if it still asks for confirmation (e.g. it
	// sees a change the page did not), ask in the same dialog and save again.
	$effect(() => {
		if (!needsConfirmation) return;
		void askConfirm(realSendingQuestion).then((ok) => {
			if (!ok) return;
			phraseConfirmed = true;
			formEl?.requestSubmit();
		});
	});

	let leaving = false;
	beforeNavigate(({ cancel, willUnload, to }) => {
		if (!dirty || leaving) return;
		if (willUnload) return cancel();
		cancel();
		if (!to) return;
		const target = to.url;
		void askConfirm({
			title: 'Wyjść bez zapisywania?',
			message: 'Zmiany w ustawieniach wysyłki nie zostały zapisane.',
			confirmLabel: 'Wyjdź bez zapisywania',
			cancelLabel: 'Zostań',
			tone: 'danger'
		}).then((ok) => {
			if (!ok) return;
			leaving = true;
			void goto(target).finally(() => (leaving = false));
		});
	});

	let testing = $state(false);
	let testChannel = $state<'email' | 'sms'>(
		untrack(() => (form?.action === 'test' && form.channel === 'sms' ? 'sms' : 'email'))
	);
</script>

<svelte:head>
	<title>Ustawienia wysyłki — DoYouSend</title>
</svelte:head>

{#snippet meta(item: SettingItem, showHint = true)}
	{@const label = labelOf(item.key)}
	{#if fields[item.key]}
		<span class="field-error" id="{item.key}-error">{fields[item.key]}</span>
	{/if}
	{#if item.unreadable}
		<span class="field-error" id="{item.key}-unreadable">
			Zapisanej wartości nie da się odczytać (zmienił się klucz szyfrujący). Wpisz ją ponownie.
		</span>
	{/if}
	<span class="meta" id="{item.key}-meta">
		{#if showHint && label.hint}<span class="hint-text">{label.hint}</span>{/if}
		<span class="source" title={item.envVar}>{sourceLabels[item.source]}</span>
		{#if item.source === 'panel' || item.unreadable}
			<label class="reset">
				<input type="checkbox" name="reset:{item.key}" />
				przywróć domyślne
			</label>
		{/if}
	</span>
{/snippet}

{#snippet field(key: string)}
	{@const item = byKey.get(key)}
	{#if item}
		{@const describedBy = [
			fields[key] ? `${key}-error` : null,
			item.unreadable ? `${key}-unreadable` : null,
			`${key}-meta`
		]
			.filter(Boolean)
			.join(' ')}
		<div class="field" class:switch-field={item.kind === 'bool'}>
			{#if item.kind === 'bool'}
				<input type="hidden" name={key} value={switches[key] ? 'true' : 'false'} />
				<label class="switch">
					<input
						type="checkbox"
						role="switch"
						id={key}
						bind:checked={switches[key]}
						aria-describedby={describedBy}
					/>
					<span class="track" aria-hidden="true"><span class="thumb"></span></span>
					<span>{labelOf(key).label}</span>
				</label>
			{:else}
				<label for={key}>{labelOf(key).label}</label>
				{#if item.kind === 'enum'}
					<select id={key} name={key} aria-describedby={describedBy}>
						{#each item.options ?? [] as option (option)}
							<option value={option} selected={valueOf(item) === option}
								>{optionLabel(key, option)}</option
							>
						{/each}
					</select>
				{:else if item.kind === 'secret'}
					<input
						id={key}
						name={key}
						type="password"
						autocomplete="new-password"
						aria-describedby={describedBy}
						placeholder={item.set ? '•••••••• ustawiony, wpisz, aby zmienić' : 'nie ustawiony'}
					/>
				{:else}
					<input
						id={key}
						name={key}
						value={valueOf(item)}
						inputmode={item.kind === 'int' || item.kind === 'port'
							? 'numeric'
							: item.kind === 'price'
								? 'decimal'
								: item.kind === 'address'
									? 'email'
									: undefined}
						autocomplete="off"
						aria-invalid={fields[key] ? 'true' : undefined}
						aria-describedby={describedBy}
					/>
				{/if}
			{/if}
			{@render meta(item)}
		</div>
	{/if}
{/snippet}

{#snippet providers(key: string, current: string, set: (v: string) => void)}
	{@const item = byKey.get(key)}
	{#if item}
		<div class="providers" role="radiogroup" aria-label={labelOf(key).label}>
			{#each item.options ?? [] as option (option)}
				<label class="provider" class:selected={current === option}>
					<input
						type="radio"
						name={key}
						value={option}
						checked={current === option}
						onchange={() => set(option)}
					/>
					<span class="provider-icon" aria-hidden="true">
						<Icon name={providerIcons[option] ?? 'sliders'} size={18} />
					</span>
					<span class="provider-text">
						<strong>{optionLabel(key, option)}</strong>
						{#if providerDescriptions[option]}<span>{providerDescriptions[option]}</span>{/if}
					</span>
				</label>
			{/each}
		</div>
		{@render meta(item, false)}
	{/if}
{/snippet}

<a class="back" href="/admin"><Icon name="arrow-left" /> Panel administratora</a>
<div class="page-head">
	<div>
		<h1>Ustawienia wysyłki</h1>
		<p class="lead">
			Zmiany działają od razu po zapisaniu, bez restartu serwera. Wartość z panelu wygrywa z plikiem
			<code>.env</code>. Klucze API są zapisywane zaszyfrowane i nigdy nie są wyświetlane.
		</p>
	</div>
	<div class="actions">
		<a class="button" href="/admin/nadawcy"><Icon name="at-sign" /> Nadawcy e-maili</a>
	</div>
</div>

{#if data.loadFailed || !settings}
	<p class="error" role="alert">Nie udało się wczytać ustawień. Odśwież stronę.</p>
{:else}
	<p class={settings.sendsExternally ? 'alert-warning' : 'alert'} role="status">
		{#if settings.sendsExternally}
			<strong>Wysyłka działa naprawdę.</strong> Zatwierdzone komunikaty trafiają do rodziców i uczniów.
		{:else if settings.dryRun}
			<strong>Tryb testowy.</strong> Nic nie wychodzi poza serwer, wysyłki są tylko zapisywane w
			historii.
			{#if settings.dryRunLocked}Wyłączenie trybu testowego jest zablokowane na tym serwerze.{/if}
		{:else}
			<strong>Operatorzy testowi.</strong> Wiadomości trafiają do Mailpita i historii, nie do odbiorców.
		{/if}
	</p>

	<form
		bind:this={formEl}
		method="POST"
		action="?/save"
		oninput={() => (dirty = true)}
		onchange={() => (dirty = true)}
		use:enhance={async ({ formData, cancel }) => {
			// The SMTP host field is only on the page for the "mailpit" provider; an
			// emptied one falls back to the default, which the backend judges.
			const typedHost = formData.get('smtp_host');
			const smtpHost =
				typeof typedHost === 'string'
					? typedHost.trim() || undefined
					: stored('smtp_host') || undefined;
			const typedBase = formData.get('smsplanet_base_url');
			const smsBaseUrl =
				typeof typedBase === 'string'
					? typedBase.trim() || undefined
					: stored('smsplanet_base_url') || undefined;
			const next = { dryRun, emailProvider, smsProvider, smtpHost, smsBaseUrl };
			if (phraseConfirmed) {
				formData.set('confirm', CONFIRM_PHRASE);
			} else if (settings && turnsRealSendingOn(settings, next)) {
				if (!(await askConfirm(realSendingQuestion))) {
					cancel();
					return;
				}
				formData.set('confirm', CONFIRM_PHRASE);
			}
			phraseConfirmed = false;
			saving = true;
			return async ({ update }) => {
				await update({ reset: false });
				saving = false;
			};
		}}
		novalidate
	>
		{#if saveForm && 'failure' in saveForm && saveForm.failure && !needsConfirmation}
			<p class="error" role="alert">{saveForm.failure}</p>
		{/if}

		<!-- 1. Test mode -->
		<section class="card" aria-labelledby="mode-heading">
			<header class="section-head">
				<h2 id="mode-heading"><Icon name="lock" size={18} /> Tryb wysyłki</h2>
			</header>
			{#if byKey.get('dry_run')}
				{@const item = byKey.get('dry_run')}
				<input type="hidden" name="dry_run" value={dryRun ? 'true' : 'false'} />
				<div class="providers" role="radiogroup" aria-labelledby="mode-heading">
					<label class="provider" class:selected={dryRun}>
						<input
							type="radio"
							name="dry_run_choice"
							checked={dryRun}
							disabled={settings.dryRunLocked}
							onchange={() => (dryRun = true)}
						/>
						<span class="provider-icon" aria-hidden="true"><Icon name="lock" size={18} /></span>
						<span class="provider-text">
							<strong>Tryb testowy</strong>
							<span>Nic nie wychodzi poza serwer, nawet z prawdziwymi operatorami.</span>
						</span>
					</label>
					<label class="provider live" class:selected={!dryRun}>
						<input
							type="radio"
							name="dry_run_choice"
							checked={!dryRun}
							disabled={settings.dryRunLocked}
							onchange={() => (dryRun = false)}
						/>
						<span class="provider-icon" aria-hidden="true"><Icon name="send" size={18} /></span>
						<span class="provider-text">
							<strong>Prawdziwa wysyłka</strong>
							<span>Wiadomości idą przez operatorów wybranych niżej. Wymaga potwierdzenia.</span>
						</span>
					</label>
				</div>
				{#if settings.dryRunLocked}
					<p class="hint">
						Tryb testowy jest zablokowany na tym serwerze (DRY_RUN_LOCK). Wyłączyć go może tylko
						osoba z dostępem do serwera.
					</p>
				{/if}
				{#if item}{@render meta(item, false)}{/if}
			{/if}
		</section>

		<!-- 2. E-mail -->
		<section class="card" aria-labelledby="email-heading">
			<header class="section-head">
				<h2 id="email-heading"><Icon name="mail" size={18} /> E-mail</h2>
			</header>
			{@render providers('email_provider', emailProvider, (v) => (emailProvider = v))}

			<div class="subsection">
				<h3>Nadawca</h3>
				<div class="grid">
					{#each layout.email.common as key (key)}{@render field(key)}{/each}
				</div>
			</div>

			{#if (layout.email.byProvider[emailProvider] ?? []).length > 0}
				<div class="subsection">
					<h3>{emailProvider === 'sendgrid' ? 'SendGrid' : 'Serwer SMTP'}</h3>
					<div class="grid">
						{#each layout.email.byProvider[emailProvider] ?? [] as key (key)}{@render field(
								key
							)}{/each}
					</div>
				</div>
			{/if}

			{#if emailProvider === 'sendgrid'}
				<details class="subsection more">
					<summary>Adres szkoły do weryfikacji nadawców</summary>
					<p class="hint">
						SendGrid wymaga adresu pocztowego w e-mailu, którym potwierdza się nowego nadawcę.
					</p>
					<div class="grid">
						{#each layout.email.sendgridAddress as key (key)}{@render field(key)}{/each}
					</div>
				</details>
			{/if}
		</section>

		<!-- 3. SMS -->
		<section class="card" aria-labelledby="sms-heading">
			<header class="section-head">
				<h2 id="sms-heading"><Icon name="smartphone" size={18} /> SMS</h2>
			</header>
			{@render providers('sms_provider', smsProvider, (v) => (smsProvider = v))}

			{#if (layout.sms.byProvider[smsProvider] ?? []).length > 0}
				<div class="subsection">
					<h3>SMSPlanet</h3>
					<div class="grid">
						{#each layout.sms.byProvider[smsProvider] ?? [] as key (key)}{@render field(key)}{/each}
					</div>
				</div>
			{/if}

			<div class="subsection">
				<h3>Nadawca</h3>
				<div class="grid">
					{#each layout.sms.senders as key (key)}{@render field(key)}{/each}
				</div>
			</div>

			<div class="subsection">
				<h3>Koszty i limity</h3>
				<div class="grid">
					{#each layout.sms.common as key (key)}{@render field(key)}{/each}
				</div>
			</div>
		</section>

		<!-- 4. Replies -->
		<section class="card" aria-labelledby="replies-heading">
			<header class="section-head">
				<h2 id="replies-heading"><Icon name="inbox" size={18} /> Odpowiedzi</h2>
			</header>
			<p class="hint">
				Odpowiedzi rodziców i uczniów trafiają do Skrzynki w aplikacji. Ustawienia poniżej są
				domyślne dla szkoły; adres nadawcy, użytkownik i pojedyncza wysyłka mogą je zmienić.
			</p>
			<div class="grid">
				{#each layout.replies.policy as key (key)}{@render field(key)}{/each}
			</div>
			<div class="subsection">
				<h3>Odpowiedzi e-mail</h3>
				<div class="grid">
					{#each layout.replies.email as key (key)}{@render field(key)}{/each}
				</div>
			</div>
			<div class="subsection">
				<h3>Odpowiedzi SMS</h3>
				<div class="grid">
					{#each layout.replies.sms as key (key)}{@render field(key)}{/each}
				</div>
			</div>
		</section>

		<!-- 5. Notion -->
		<details class="card notion">
			<summary>
				<span class="section-title"
					><Icon name="file-text" size={18} /> Import odbiorców z Notion</span
				>
				<span class="hint">
					{byKey.get('notion_token')?.set ? 'skonfigurowany' : 'nieskonfigurowany'}
				</span>
			</summary>
			<div class="grid">
				{#each layout.notion as key (key)}{@render field(key)}{/each}
			</div>
		</details>

		{#if otherItems.length > 0}
			<section class="card" aria-labelledby="other-heading">
				<h2 id="other-heading">Pozostałe</h2>
				<div class="grid">
					{#each otherItems as item (item.key)}{@render field(item.key)}{/each}
				</div>
			</section>
		{/if}

		<div class="save-bar" class:dirty>
			<button type="submit" class="primary" disabled={saving} aria-busy={saving}>
				{#if saving}<span class="spinner" aria-hidden="true"></span>{:else}<Icon
						name="check"
					/>{/if}
				{saving ? 'Zapisuję…' : 'Zapisz ustawienia'}
			</button>
			<span class="hint" aria-live="polite">
				{#if dirty}<span class="dot unsaved" aria-hidden="true"></span> Masz niezapisane zmiany{:else}Zmiany
					działają od razu po zapisaniu{/if}
			</span>
		</div>
	</form>

	<section class="card test" aria-labelledby="test-heading">
		<h2 id="test-heading"><Icon name="send" size={18} /> Wyślij wiadomość testową</h2>
		<p class="hint">
			Sprawdza zapisane ustawienia jedną wiadomością, która nie trafia do historii wysyłek. W trybie
			testowym nic nie wychodzi na zewnątrz.
		</p>
		<form
			method="POST"
			action="?/test"
			use:enhance={() => {
				testing = true;
				return async ({ update }) => {
					await update({ reset: false });
					testing = false;
				};
			}}
			novalidate
		>
			<div class="tabs channels" role="radiogroup" aria-label="Kanał">
				<label class="segment" class:on={testChannel === 'email'}
					><input type="radio" name="channel" value="email" bind:group={testChannel} />
					<Icon name="mail" /> E-mail</label
				>
				<label class="segment" class:on={testChannel === 'sms'}
					><input type="radio" name="channel" value="sms" bind:group={testChannel} />
					<Icon name="smartphone" /> SMS</label
				>
			</div>
			<div class="field">
				<label for="test-to">
					{testChannel === 'sms' ? 'Numer telefonu' : 'Adres e-mail (opcjonalnie)'}
				</label>
				<input
					id="test-to"
					name="to"
					type={testChannel === 'sms' ? 'tel' : 'email'}
					value={testForm?.to ?? ''}
					autocomplete="off"
					placeholder={testChannel === 'sms' ? '+48 500 100 101' : 'pusty = Twój adres logowania'}
					aria-invalid={testForm && 'failure' in testForm ? 'true' : undefined}
					aria-describedby={testForm && 'failure' in testForm ? 'test-error' : undefined}
				/>
			</div>
			<button type="submit" disabled={testing} aria-busy={testing}>
				{#if testing}<span class="spinner" aria-hidden="true"></span>{:else}<Icon
						name="send"
					/>{/if}
				{testing ? 'Wysyłam…' : 'Wyślij wiadomość testową'}
			</button>
			<!-- The result sits under the button, so nothing above it moves. -->
			<div aria-live="polite">
				{#if testForm && 'done' in testForm}
					<p class={testForm.dryRun ? 'alert' : 'notice'}>{testForm.done}</p>
				{/if}
			</div>
			{#if testForm && 'failure' in testForm}
				<p class="error" role="alert" id="test-error">{testForm.failure}</p>
			{/if}
		</form>
	</section>
{/if}

<style>
	form {
		display: flex;
		flex-direction: column;
		gap: var(--space-4);
		max-width: 52rem;
	}
	.card {
		margin: 0;
		display: flex;
		flex-direction: column;
		gap: var(--space-4);
	}
	.section-head h2,
	.test h2 {
		display: flex;
		align-items: center;
		gap: var(--space-2);
		margin: 0;
		font-size: var(--text-lg);
	}
	.section-head :global(svg),
	.test h2 :global(svg),
	.section-title :global(svg) {
		color: var(--color-text-muted);
	}

	/* Provider and mode choices */
	.providers {
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(min(16rem, 100%), 1fr));
		gap: var(--space-2);
	}
	.provider {
		position: relative;
		display: flex;
		align-items: flex-start;
		gap: var(--space-3);
		padding: var(--space-3) var(--space-4);
		border: 1px solid var(--color-border-strong);
		border-radius: var(--radius-lg);
		background: var(--color-surface);
		font-weight: 400;
		cursor: pointer;
		transition:
			border-color var(--dur-fast) var(--ease),
			background-color var(--dur-fast) var(--ease);
	}
	.provider:hover {
		border-color: var(--color-text-faint);
		background: var(--color-surface-hover);
	}
	.provider input {
		position: absolute;
		top: var(--space-3);
		right: var(--space-3);
	}
	.provider.selected {
		border-color: var(--color-primary);
		background: var(--color-primary-soft);
		box-shadow: inset 0 0 0 1px var(--color-primary);
	}
	.provider.live.selected {
		border-color: var(--color-warning-border);
		background: var(--color-warning-soft);
		box-shadow: inset 0 0 0 1px var(--color-warning-border);
	}
	.provider:has(input:focus-visible) {
		outline: 2px solid var(--color-focus);
		outline-offset: 2px;
	}
	.provider:has(input:disabled) {
		cursor: not-allowed;
		opacity: 0.6;
	}
	.provider-icon {
		display: grid;
		place-items: center;
		width: 2rem;
		height: 2rem;
		flex: none;
		border-radius: var(--radius);
		background: var(--color-surface-muted);
		border: 1px solid var(--color-border);
		color: var(--color-text-muted);
	}
	.provider.selected .provider-icon {
		color: var(--color-primary);
	}
	.provider-text {
		display: flex;
		flex-direction: column;
		gap: 0.125rem;
		padding-right: var(--space-5);
	}
	.provider-text strong {
		font-weight: 500;
	}
	.provider-text span {
		color: var(--color-text-muted);
		font-size: var(--text-sm);
	}

	/* Fields */
	.subsection {
		display: flex;
		flex-direction: column;
		gap: var(--space-3);
		padding-top: var(--space-4);
		border-top: 1px solid var(--color-border);
	}
	.subsection h3 {
		margin: 0;
		font-size: var(--text-base);
	}
	.grid {
		display: grid;
		grid-template-columns: repeat(auto-fill, minmax(min(20rem, 100%), 1fr));
		gap: var(--space-4) var(--space-5);
	}
	.field {
		min-width: 0;
	}
	.field input:not([type='checkbox'], [type='hidden']),
	.field select {
		width: 100%;
	}
	.meta {
		display: flex;
		flex-wrap: wrap;
		align-items: baseline;
		gap: var(--space-1) var(--space-3);
		font-size: var(--text-xs);
		color: var(--color-text-faint);
	}
	.hint-text {
		color: var(--color-text-muted);
		font-size: var(--text-sm);
		flex-basis: 100%;
	}
	.source {
		cursor: help;
	}
	.reset {
		display: inline-flex;
		align-items: center;
		gap: var(--space-1);
		font-weight: 400;
		color: var(--color-text-muted);
	}
	.reset input {
		width: 0.875rem;
		height: 0.875rem;
	}
	details.more > summary {
		font-weight: 500;
	}
	details.more .hint {
		margin: 0;
	}

	/* Yes/no switches */
	.switch-field {
		justify-content: center;
	}
	.switch {
		display: inline-flex;
		align-items: center;
		gap: var(--space-3);
		cursor: pointer;
	}
	.switch input {
		position: absolute;
		opacity: 0;
		width: 1px;
		height: 1px;
	}
	.track {
		position: relative;
		width: 2.25rem;
		height: 1.25rem;
		flex: none;
		border-radius: 999px;
		background: var(--color-border-strong);
		transition: background-color var(--dur) var(--ease);
	}
	.thumb {
		position: absolute;
		top: 0.125rem;
		left: 0.125rem;
		width: 1rem;
		height: 1rem;
		border-radius: 50%;
		background: var(--color-surface);
		box-shadow: var(--shadow-sm);
		transition: transform var(--dur) var(--ease);
	}
	.switch input:checked + .track {
		background: var(--color-primary);
	}
	.switch input:checked + .track .thumb {
		transform: translateX(1rem);
	}
	.switch input:focus-visible + .track {
		outline: 2px solid var(--color-focus);
		outline-offset: 2px;
	}

	/* Notion, folded by default */
	.notion > summary {
		display: flex;
		width: 100%;
	}
	.notion > summary .hint {
		margin-left: auto;
	}
	.section-title {
		display: inline-flex;
		align-items: center;
		gap: var(--space-2);
		font-size: var(--text-lg);
		font-weight: 600;
	}
	.notion:not([open]) {
		gap: 0;
	}

	/* Save bar */
	.save-bar {
		position: sticky;
		bottom: 0;
		z-index: 5;
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: var(--space-3);
		padding: var(--space-3) var(--space-4);
		margin: 0 calc(-1 * var(--space-4));
		background: color-mix(in srgb, var(--color-bg) 92%, transparent);
		backdrop-filter: blur(8px);
		border-top: 1px solid var(--color-border);
	}
	.save-bar .hint {
		display: inline-flex;
		align-items: center;
		gap: var(--space-2);
	}
	.unsaved {
		color: var(--color-warning);
	}

	/* Test message */
	.test {
		max-width: 52rem;
		margin-top: var(--space-6);
	}
	.test form {
		gap: var(--space-3);
		max-width: 28rem;
	}
	.test p {
		margin: 0;
	}
	.test button[type='submit'] {
		align-self: flex-start;
	}
	.channels {
		margin: 0;
	}
	.segment {
		position: relative;
		display: inline-flex;
		align-items: center;
		gap: var(--space-2);
		min-height: 2rem;
		padding: 0.25rem 0.75rem;
		border: 1px solid transparent;
		border-radius: var(--radius-sm);
		color: var(--color-text-muted);
		font-size: var(--text-sm);
		font-weight: 500;
		cursor: pointer;
	}
	.segment input {
		position: absolute;
		opacity: 0;
		pointer-events: none;
	}
	.segment.on {
		background: var(--color-surface);
		border-color: var(--color-border);
		color: var(--color-text);
		box-shadow: var(--shadow-sm);
	}
	.segment:has(input:focus-visible) {
		outline: 2px solid var(--color-focus);
		outline-offset: 1px;
	}
</style>
