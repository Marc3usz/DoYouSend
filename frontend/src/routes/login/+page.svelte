<script lang="ts">
	import { enhance } from '$app/forms';
	import Icon from '$lib/components/Icon.svelte';
	import type { PageProps } from './$types';

	let { data, form }: PageProps = $props();

	let submitting = $state(false);
	let showPassword = $state(false);
</script>

<svelte:head>
	<title>Logowanie — DoYouSend</title>
</svelte:head>

<section class="login">
	<div class="mark" aria-hidden="true"><Icon name="mail" size={20} /></div>
	<h1>Logowanie</h1>
	<p class="lead">Komunikaty szkoły do rodziców i uczniów, e-mailem i SMS-em</p>

	{#if data.backendDown && !form?.failure}
		<p class="alert-warning" role="status">
			Serwer chwilowo nie odpowiada, więc nie udało się sprawdzić Twojej sesji. Spróbuj za chwilę
			albo zaloguj się ponownie.
		</p>
	{/if}

	<form
		method="POST"
		use:enhance={({ formElement }) => {
			submitting = true;
			return async ({ update }) => {
				// Keep the e-mail after a failed attempt, but never the password.
				await update({ reset: false });
				const password = formElement.elements.namedItem('password');
				if (password instanceof HTMLInputElement) password.value = '';
				submitting = false;
			};
		}}
	>
		{#if form?.failure}
			<div class="error" role="alert"><p>{form.failure}</p></div>
		{/if}

		<label class="field">
			E-mail
			<input
				name="email"
				type="email"
				autocomplete="username"
				required
				value={form?.email ?? ''}
				placeholder="imie.nazwisko@szkola.example.test"
			/>
		</label>
		<div class="field">
			<label for="password">Hasło</label>
			<div class="password">
				<input
					id="password"
					name="password"
					type={showPassword ? 'text' : 'password'}
					autocomplete="current-password"
					required
				/>
				<button
					type="button"
					class="ghost small icon-only"
					aria-pressed={showPassword}
					onclick={() => (showPassword = !showPassword)}
					title={showPassword ? 'Ukryj hasło' : 'Pokaż hasło'}
				>
					<Icon name={showPassword ? 'lock' : 'eye'} />
					<span class="visually-hidden">{showPassword ? 'Ukryj hasło' : 'Pokaż hasło'}</span>
				</button>
			</div>
		</div>
		<button type="submit" class="primary submit" disabled={submitting} aria-busy={submitting}>
			{#if submitting}<span class="spinner"></span> Loguję…{:else}Zaloguj{/if}
		</button>
	</form>

	<p class="hint">
		Nie masz konta albo nie pamiętasz hasła? Poproś administratora szkoły, konta zakłada on w panelu
		administratora.
	</p>
</section>

<style>
	.login {
		max-width: 25rem;
		margin: var(--space-6) auto;
		padding: var(--space-6);
		background: var(--color-surface);
		border: 1px solid var(--color-border);
		border-radius: var(--radius-xl);
		box-shadow: var(--shadow);
	}
	.mark {
		display: grid;
		place-items: center;
		width: 2.5rem;
		height: 2.5rem;
		margin-bottom: var(--space-4);
		border-radius: var(--radius);
		background: var(--color-primary);
		color: var(--color-on-primary);
	}
	h1 {
		margin-bottom: var(--space-1);
	}
	.lead {
		margin-bottom: 0;
	}
	form {
		display: flex;
		flex-direction: column;
		gap: var(--space-4);
		margin: var(--space-5) 0;
	}
	.password {
		position: relative;
	}
	.password input {
		width: 100%;
		padding-right: 2.75rem;
	}
	.password button {
		position: absolute;
		right: var(--space-1);
		top: 50%;
		transform: translateY(-50%);
	}
	.password button:active:not(:disabled) {
		transform: translateY(-50%) scale(0.96);
	}
	.submit {
		width: 100%;
		margin-top: var(--space-1);
	}
	.hint {
		margin: 0;
	}
	@media (max-width: 30rem) {
		.login {
			margin: var(--space-2) auto;
			padding: var(--space-5);
		}
	}
</style>
