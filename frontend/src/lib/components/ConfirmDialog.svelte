<!--
	The one confirmation dialog of the app, mounted in the root layout. Pages ask
	through askConfirm() from feedback.svelte.ts. A native <dialog> gives the
	focus trap, Escape and the inert page behind it; focus goes back to the
	button that opened it.
-->
<script lang="ts">
	import { tick } from 'svelte';
	import Icon from './Icon.svelte';
	import { confirmer, phraseMatches } from './feedback.svelte';

	let dialog = $state<HTMLDialogElement | null>(null);
	let cancelButton = $state<HTMLButtonElement | null>(null);
	let confirmButton = $state<HTMLButtonElement | null>(null);
	let opener: HTMLElement | null = null;

	const current = $derived(confirmer.current);
	const danger = $derived(current?.options.tone === 'danger');
	const phrase = $derived(current?.options.requireText ?? '');
	let typed = $state('');
	let phraseInput = $state<HTMLInputElement | null>(null);
	const canConfirm = $derived(phrase === '' || phraseMatches(typed, phrase));

	$effect(() => {
		if (!dialog) return;
		if (current && !dialog.open) {
			opener = document.activeElement instanceof HTMLElement ? document.activeElement : null;
			typed = '';
			dialog.showModal();
			// A phrase to type gets the focus; otherwise a destructive question starts on
			// "Anuluj", so Enter does not delete by accident.
			void tick().then(() =>
				(phrase ? phraseInput : danger ? cancelButton : confirmButton)?.focus()
			);
		} else if (!current && dialog.open) {
			dialog.close();
		}
	});

	function answer(ok: boolean) {
		if (ok && !canConfirm) return;
		confirmer.settle(ok);
		dialog?.close();
		opener?.focus();
		opener = null;
	}

	function onBackdrop(e: MouseEvent) {
		// A click on the dialog box itself has the box as target only on its padding;
		// the backdrop is the dialog element outside the inner panel.
		if (e.target === dialog) answer(false);
	}
</script>

<dialog
	bind:this={dialog}
	class="confirm-dialog"
	aria-labelledby="confirm-dialog-title"
	aria-describedby={current?.options.message ? 'confirm-dialog-message' : undefined}
	oncancel={(e) => {
		e.preventDefault();
		answer(false);
	}}
	onclick={onBackdrop}
>
	{#if current}
		<div class="panel">
			<div class="head">
				{#if danger}
					<span class="mark danger"><Icon name="alert-triangle" size={18} /></span>
				{:else}
					<span class="mark"><Icon name="info" size={18} /></span>
				{/if}
				<h2 id="confirm-dialog-title">{current.options.title}</h2>
			</div>
			{#if current.options.message}
				<p id="confirm-dialog-message">{current.options.message}</p>
			{/if}
			{#if phrase}
				<label class="phrase">
					<span>Wpisz <strong>{phrase}</strong>, żeby potwierdzić</span>
					<input
						bind:this={phraseInput}
						bind:value={typed}
						autocomplete="off"
						spellcheck="false"
						onkeydown={(e) => {
							if (e.key === 'Enter') {
								e.preventDefault();
								answer(true);
							}
						}}
					/>
				</label>
			{/if}
			<div class="actions">
				<button type="button" bind:this={cancelButton} onclick={() => answer(false)}>
					{current.options.cancelLabel ?? 'Anuluj'}
				</button>
				<button
					type="button"
					bind:this={confirmButton}
					class={danger ? 'danger-solid' : 'primary'}
					disabled={!canConfirm}
					onclick={() => answer(true)}
				>
					{current.options.confirmLabel ?? 'Potwierdź'}
				</button>
			</div>
		</div>
	{/if}
</dialog>

<style>
	.confirm-dialog {
		padding: 0;
		border: 1px solid var(--color-border);
		border-radius: var(--radius-xl);
		background: var(--color-surface);
		color: var(--color-text);
		box-shadow: var(--shadow-lg);
		width: min(28rem, calc(100vw - 2rem));
		max-height: calc(100dvh - 2rem);
		overflow: auto;
	}
	.confirm-dialog[open] {
		animation: dialog-in var(--dur-slow) var(--ease);
	}
	.confirm-dialog::backdrop {
		background: var(--color-backdrop);
		animation: backdrop-in var(--dur-slow) var(--ease);
	}
	.panel {
		padding: var(--space-5);
	}
	.head {
		display: flex;
		align-items: flex-start;
		gap: var(--space-3);
	}
	.mark {
		display: grid;
		place-items: center;
		width: 2.25rem;
		height: 2.25rem;
		flex: none;
		border-radius: 50%;
		background: var(--color-primary-soft);
		color: var(--color-primary);
	}
	.mark.danger {
		background: var(--color-danger-soft);
		color: var(--color-danger);
	}
	h2 {
		margin: 0;
		padding-top: 0.375rem;
		font-size: var(--text-lg);
	}
	p {
		margin: var(--space-3) 0 0;
		padding-left: calc(2.25rem + var(--space-3));
		color: var(--color-text-muted);
		text-wrap: pretty;
	}
	.phrase {
		display: flex;
		flex-direction: column;
		gap: var(--space-2);
		margin: var(--space-4) 0 0;
		padding-left: calc(2.25rem + var(--space-3));
		font-weight: 400;
		font-size: var(--text-sm);
		color: var(--color-text-muted);
	}
	.phrase strong {
		color: var(--color-text);
		font-family: var(--font-mono);
		letter-spacing: 0.04em;
	}
	.phrase input {
		font-family: var(--font-mono);
		letter-spacing: 0.04em;
	}
	@media (max-width: 30rem) {
		.phrase {
			padding-left: 0;
		}
	}
	.actions {
		display: flex;
		justify-content: flex-end;
		flex-wrap: wrap;
		gap: var(--space-2);
		margin-top: var(--space-5);
	}
	@media (max-width: 30rem) {
		.actions {
			flex-direction: column-reverse;
		}
		.actions button {
			width: 100%;
		}
		p {
			padding-left: 0;
		}
	}
	@keyframes dialog-in {
		from {
			opacity: 0;
			transform: translateY(8px) scale(0.98);
		}
	}
	@keyframes backdrop-in {
		from {
			opacity: 0;
		}
	}
</style>
