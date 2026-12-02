<script lang="ts">
	import { enhance } from '$app/forms';
	import Icon, { type IconName } from '$lib/components/Icon.svelte';
	import type { RecipientFormErrors, RecipientFormValues } from './form';

	type Props = {
		values: RecipientFormValues;
		errors?: RecipientFormErrors;
		failure?: string | null;
		submitLabel: string;
		/** Form action, e.g. "?/save"; the default action when not set. */
		action?: string;
	};

	let { values, errors, failure = null, submitLabel, action }: Props = $props();

	let saving = $state(false);
	const fields = $derived(errors?.fields ?? {});

	const preferenceOptions: { value: string; label: string; icon: IconName | null }[] = [
		{ value: '', label: 'Brak preferencji', icon: null },
		{ value: 'email', label: 'E-mail', icon: 'mail' },
		{ value: 'sms', label: 'SMS', icon: 'smartphone' }
	];
</script>

<!-- reset: false keeps what was typed when the save is rejected; after a
     successful edit the page data is reloaded and fills the fields again. -->
<form
	method="POST"
	{action}
	novalidate
	use:enhance={() => {
		saving = true;
		return async ({ update }) => {
			await update({ reset: false });
			saving = false;
		};
	}}
>
	{#if failure}
		<div class="error" role="alert"><p>{failure}</p></div>
	{/if}

	<div class="row">
		<label class="field">
			Imię
			<input
				name="firstName"
				value={values.firstName}
				autocomplete="off"
				aria-invalid={fields.firstName ? 'true' : undefined}
				aria-describedby={fields.firstName ? 'err-firstName' : undefined}
			/>
			{#if fields.firstName}<span class="field-error" id="err-firstName">{fields.firstName}</span
				>{/if}
		</label>
		<label class="field">
			Nazwisko
			<input
				name="lastName"
				value={values.lastName}
				autocomplete="off"
				aria-invalid={fields.lastName ? 'true' : undefined}
				aria-describedby={fields.lastName ? 'err-lastName' : undefined}
			/>
			{#if fields.lastName}<span class="field-error" id="err-lastName">{fields.lastName}</span>{/if}
		</label>
	</div>

	<div class="row">
		<label class="field">
			Typ
			<select
				name="type"
				value={values.type}
				aria-invalid={fields.type ? 'true' : undefined}
				aria-describedby={fields.type ? 'err-type' : undefined}
			>
				<option value="">— wybierz —</option>
				<option value="parent">rodzic</option>
				<option value="student">uczeń</option>
			</select>
			{#if fields.type}<span class="field-error" id="err-type">{fields.type}</span>{/if}
		</label>

		<label class="field">
			Klasy
			<input
				name="classes"
				value={values.classes}
				autocomplete="off"
				placeholder="np. 3A albo 1B, 3A"
				aria-invalid={fields.classes ? 'true' : undefined}
				aria-describedby={fields.classes ? 'err-classes' : 'hint-classes'}
			/>
			{#if fields.classes}<span class="field-error" id="err-classes">{fields.classes}</span>{/if}
		</label>
	</div>
	{#if !fields.classes}
		<p class="hint" id="hint-classes">
			Uczeń: jego klasa. Rodzic: klasy dzieci, po przecinku. Na tej podstawie powstają grupy
			„Uczniowie klasy 3A” i „Rodzice uczniów klasy 3A”.
		</p>
	{/if}

	<fieldset aria-describedby={fields.contact ? 'err-contact' : 'hint-contact'}>
		<legend>Kontakt</legend>
		<p class="hint" id="hint-contact">
			Podaj co najmniej jedno: e-mail albo telefon. Numer bez kierunkowego zostanie zapisany jako
			polski (+48).
		</p>
		{#if fields.contact}<p class="field-error" id="err-contact">{fields.contact}</p>{/if}
		<div class="row">
			<label class="field">
				<span class="with-icon"><Icon name="mail" /> E-mail</span>
				<input
					type="email"
					name="email"
					value={values.email}
					autocomplete="off"
					placeholder="jan.kowalski@example.test"
					aria-invalid={fields.email ? 'true' : undefined}
					aria-describedby={fields.email ? 'err-email' : undefined}
				/>
				{#if fields.email}<span class="field-error" id="err-email">{fields.email}</span>{/if}
			</label>
			<label class="field">
				<span class="with-icon"><Icon name="smartphone" /> Telefon</span>
				<input
					type="tel"
					name="phone"
					value={values.phone}
					autocomplete="off"
					placeholder="+48 500 100 101"
					aria-invalid={fields.phone ? 'true' : undefined}
					aria-describedby={fields.phone ? 'err-phone' : undefined}
				/>
				{#if fields.phone}<span class="field-error" id="err-phone">{fields.phone}</span>{/if}
			</label>
		</div>
		<div class="field" role="radiogroup" aria-labelledby="pref-label" aria-describedby="hint-pref">
			<span id="pref-label" class="pref-label">Preferowany kanał</span>
			<div class="pref-options">
				{#each preferenceOptions as option (option.value)}
					<label class="pref-option">
						<input
							type="radio"
							name="contactPreference"
							value={option.value}
							checked={values.contactPreference === option.value}
						/>
						{#if option.icon}<Icon name={option.icon} />{/if}
						{option.label}
					</label>
				{/each}
			</div>
			<span class="hint" id="hint-pref">
				Liczy się tylko przy wysyłce „wedle preferencji”: ta osoba dostanie wiadomość wybranym
				kanałem, np. tylko e-mailem przy mniej pilnych sprawach.
			</span>
			{#if fields.contactPreference}<span class="field-error">{fields.contactPreference}</span>{/if}
		</div>
		{#if errors?.duplicateOf}
			<p class="duplicate">
				<a href="/odbiorcy/{errors.duplicateOf}">Zobacz odbiorcę, który ma już te dane</a>
			</p>
		{/if}
	</fieldset>

	<div class="submit">
		<button type="submit" class="primary" disabled={saving} aria-busy={saving}>
			{#if saving}<span class="spinner" aria-hidden="true"></span>{:else}<Icon name="check" />{/if}
			{submitLabel}
		</button>
	</div>
</form>

<style>
	form {
		display: flex;
		flex-direction: column;
		gap: var(--space-4);
		max-width: 40rem;
	}
	.row {
		display: flex;
		gap: var(--space-4);
		flex-wrap: wrap;
	}
	.row .field {
		flex: 1 1 14rem;
	}
	.row + .hint {
		margin: calc(-1 * var(--space-2)) 0 0;
	}
	fieldset {
		display: flex;
		flex-direction: column;
		gap: var(--space-3);
		margin: 0;
	}
	fieldset .hint,
	fieldset .field-error,
	.duplicate {
		margin: 0;
	}
	.with-icon {
		display: inline-flex;
		align-items: center;
		gap: var(--space-2);
	}
	.with-icon :global(svg) {
		color: var(--color-text-muted);
	}
	.submit {
		display: flex;
	}
	.pref-label {
		font-weight: 500;
	}
	.pref-options {
		display: inline-flex;
		flex-wrap: wrap;
		gap: var(--space-1);
		width: fit-content;
		max-width: 100%;
		padding: var(--space-1);
		background: var(--color-surface-muted);
		border: 1px solid var(--color-border);
		border-radius: var(--radius);
	}
	.pref-option {
		display: inline-flex;
		align-items: center;
		gap: var(--space-2);
		min-height: 2rem;
		padding: 0 var(--space-3);
		border: 1px solid transparent;
		border-radius: var(--radius-sm);
		color: var(--color-text-muted);
		font-size: var(--text-sm);
		font-weight: 500;
		cursor: pointer;
		transition:
			background-color var(--dur-fast) var(--ease),
			color var(--dur-fast) var(--ease);
	}
	.pref-option input {
		position: absolute;
		opacity: 0;
		pointer-events: none;
	}
	.pref-option:hover {
		color: var(--color-text);
	}
	.pref-option:has(input:checked) {
		background: var(--color-surface);
		border-color: var(--color-border);
		color: var(--color-text);
		box-shadow: var(--shadow-sm);
	}
	.pref-option:has(input:focus-visible) {
		outline: 2px solid var(--color-focus);
		outline-offset: 1px;
	}
</style>
