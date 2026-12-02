<script lang="ts">
	import { enhance } from '$app/forms';
	import Icon from '$lib/components/Icon.svelte';
	import type { GroupFormErrors, GroupFormValues } from './messages';

	type Props = {
		values: GroupFormValues;
		errors?: GroupFormErrors;
		failure?: string | null;
		submitLabel: string;
		action: string;
	};

	let { values, errors = {}, failure = null, submitLabel, action }: Props = $props();

	let saving = $state(false);
</script>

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
	<label class="field">
		Nazwa
		<input
			name="name"
			value={values.name}
			maxlength="100"
			autocomplete="off"
			aria-invalid={errors.name ? 'true' : undefined}
			aria-describedby={errors.name ? 'err-name' : undefined}
		/>
		{#if errors.name}<span class="field-error" id="err-name">{errors.name}</span>{/if}
	</label>
	<label class="field">
		<span>Opis <span class="hint">(opcjonalnie)</span></span>
		<textarea
			name="description"
			rows="2"
			maxlength="500"
			aria-invalid={errors.description ? 'true' : undefined}
			aria-describedby={errors.description ? 'err-description' : undefined}
			>{values.description}</textarea
		>
		{#if errors.description}
			<span class="field-error" id="err-description">{errors.description}</span>
		{/if}
	</label>
	<div>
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
</style>
