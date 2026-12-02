<script lang="ts">
	import { enhance } from '$app/forms';
	import { roleLabels } from '$lib/access';
	import Icon from '$lib/components/Icon.svelte';
	import { toast } from '$lib/components/feedback.svelte';
	import { addressText, senderKindLabels, senderReasonText } from '$lib/format/senders';
	import type { PageProps } from './$types';
	import { MIN_PASSWORD_LENGTH, type PasswordFields } from './account';

	let { data, form }: PageProps = $props();

	const fields: PasswordFields = $derived((form && 'fields' in form ? form.fields : null) ?? {});
	let saving = $state(false);

	const initials = $derived(
		(data.user?.fullName ?? '')
			.split(/\s+/)
			.filter(Boolean)
			.slice(0, 2)
			.map((w) => w[0]?.toUpperCase() ?? '')
			.join('')
	);

	// A changed password is confirmed in the corner, so the form does not move.
	$effect(() => {
		if (form && 'done' in form && form.done) toast(form.done);
	});
</script>

<svelte:head>
	<title>Moje konto — DoYouSend</title>
</svelte:head>

<div class="page-head">
	<h1>Moje konto</h1>
</div>

<div class="layout">
	{#if data.user}
		<section class="card profile" aria-label="Dane konta">
			<div class="who">
				<span class="avatar" aria-hidden="true">{initials}</span>
				<div>
					<p class="name">{data.user.fullName}</p>
					<span class="badge">{roleLabels[data.user.role]}</span>
				</div>
			</div>
			<dl>
				<dt>E-mail (login)</dt>
				<dd>{data.user.email}</dd>
			</dl>
			<p class="hint">Imię, nazwisko i rolę zmienia administrator.</p>
		</section>
	{/if}

	<section class="card" aria-labelledby="password-heading">
		<h2 id="password-heading"><Icon name="key" size={18} /> Zmiana hasła</h2>
		<form
			method="POST"
			action="?/password"
			use:enhance={() => {
				saving = true;
				return async ({ update }) => {
					// Never keep passwords in the fields, whatever the outcome.
					await update({ reset: true });
					saving = false;
				};
			}}
			novalidate
		>
			{#if form && 'failure' in form && form.failure}
				<p class="error" role="alert">{form.failure}</p>
			{/if}

			<div class="field">
				<label for="currentPassword">Obecne hasło</label>
				<input
					id="currentPassword"
					name="currentPassword"
					type="password"
					autocomplete="current-password"
					aria-invalid={fields.currentPassword ? 'true' : undefined}
					aria-describedby={fields.currentPassword ? 'currentPassword-error' : undefined}
				/>
				{#if fields.currentPassword}
					<span class="field-error" id="currentPassword-error">{fields.currentPassword}</span>
				{/if}
			</div>

			<div class="field">
				<label for="newPassword">Nowe hasło</label>
				<input
					id="newPassword"
					name="newPassword"
					type="password"
					autocomplete="new-password"
					minlength={MIN_PASSWORD_LENGTH}
					aria-invalid={fields.newPassword ? 'true' : undefined}
					aria-describedby={fields.newPassword ? 'newPassword-error' : 'newPassword-hint'}
				/>
				{#if fields.newPassword}
					<span class="field-error" id="newPassword-error">{fields.newPassword}</span>
				{:else}
					<span class="hint" id="newPassword-hint"
						>Co najmniej {MIN_PASSWORD_LENGTH} znaków. Najłatwiej zapamiętać kilka słów.</span
					>
				{/if}
			</div>

			<div class="field">
				<label for="repeat">Powtórz nowe hasło</label>
				<input
					id="repeat"
					name="repeat"
					type="password"
					autocomplete="new-password"
					aria-invalid={fields.repeat ? 'true' : undefined}
					aria-describedby={fields.repeat ? 'repeat-error' : undefined}
				/>
				{#if fields.repeat}
					<span class="field-error" id="repeat-error">{fields.repeat}</span>
				{/if}
			</div>

			<button type="submit" class="primary" disabled={saving} aria-busy={saving}>
				{#if saving}<span class="spinner" aria-hidden="true"></span>{/if}
				{saving ? 'Zmieniam…' : 'Zmień hasło'}
			</button>
		</form>
	</section>

	<section class="card senders-card" aria-labelledby="senders-heading">
		<h2 id="senders-heading"><Icon name="at-sign" size={18} /> Adresy, z których wysyłasz</h2>
		{#if data.senders === null}
			<p class="error" role="alert">Nie udało się wczytać adresów. Odśwież stronę.</p>
		{:else if data.senders.items.length === 0}
			<div class="empty">
				<p>Nie masz jeszcze żadnego adresu nadawcy. Poproś administratora.</p>
			</div>
		{:else}
			<ul class="senders">
				{#each data.senders.items as option (option.id)}
					<li>
						<span class="addr">
							<strong>{addressText(option)}</strong>
							<span class="hint">{senderKindLabels[option.kind]}</span>
						</span>
						<span class="tags">
							{#if option.id === data.senders.defaultId}<span class="badge info">domyślny</span
								>{/if}
							{#if option.usable}
								<span class="badge success"><span class="dot"></span>gotowy</span>
							{:else}
								<span class="badge warning"
									><span class="dot"></span>{senderReasonText(option.reason)}</span
								>
							{/if}
						</span>
					</li>
				{/each}
			</ul>
			<p class="hint">
				Adres wybierasz przy każdej wiadomości w polu „Nadawca e-maila”. Adresy, których nie da się
				jeszcze użyć, przygotowuje administrator.
			</p>
		{/if}
	</section>
</div>

<style>
	.layout {
		display: grid;
		grid-template-columns: minmax(0, 20rem) minmax(0, 1fr);
		gap: var(--space-5);
		align-items: start;
	}
	.layout > .card {
		margin: 0;
	}
	.senders-card {
		grid-column: 2;
	}
	@media (max-width: 56rem) {
		.layout {
			grid-template-columns: minmax(0, 1fr);
		}
		.senders-card {
			grid-column: auto;
		}
	}
	.profile {
		grid-row: span 2;
	}
	.who {
		display: flex;
		align-items: center;
		gap: var(--space-3);
		margin-bottom: var(--space-4);
	}
	.avatar {
		display: grid;
		place-items: center;
		width: 3rem;
		height: 3rem;
		flex: none;
		border-radius: 50%;
		background: var(--color-surface-sunken);
		border: 1px solid var(--color-border);
		color: var(--color-text-muted);
		font-weight: 600;
	}
	.name {
		margin: 0 0 var(--space-1);
		font-size: var(--text-lg);
		font-weight: 600;
	}
	dl {
		margin: 0 0 var(--space-3);
	}
	dt {
		color: var(--color-text-muted);
		font-size: var(--text-sm);
	}
	dd {
		margin: 0;
		overflow-wrap: anywhere;
	}
	h2 {
		display: flex;
		align-items: center;
		gap: var(--space-2);
		font-size: var(--text-lg);
	}
	h2 :global(svg) {
		color: var(--color-text-muted);
	}
	form {
		display: flex;
		flex-direction: column;
		gap: var(--space-4);
		max-width: 26rem;
	}
	button {
		align-self: flex-start;
	}
	.senders {
		list-style: none;
		padding: 0;
		margin: 0 0 var(--space-3);
		border: 1px solid var(--color-border);
		border-radius: var(--radius);
	}
	.senders li {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		justify-content: space-between;
		gap: var(--space-2) var(--space-4);
		padding: var(--space-3) var(--space-4);
		overflow-wrap: anywhere;
	}
	.senders li + li {
		border-top: 1px solid var(--color-border);
	}
	.addr {
		display: flex;
		flex-direction: column;
		min-width: 0;
	}
	.tags {
		display: flex;
		flex-wrap: wrap;
		gap: var(--space-1);
	}
</style>
