<!--
	Short confirmations ("Zapisano", "Skopiowano") in the bottom corner. They
	float over the page, so nothing below them moves when one appears.
	Screen readers hear them through the live region.
-->
<script lang="ts">
	import { flip } from 'svelte/animate';
	import { fly } from 'svelte/transition';
	import Icon from './Icon.svelte';
	import { toasts } from './feedback.svelte';

	const icons = { success: 'check-circle', error: 'alert-circle', info: 'info' } as const;
	const reduced =
		typeof matchMedia === 'function' && matchMedia('(prefers-reduced-motion: reduce)').matches;
</script>

<div class="toaster" role="status" aria-live="polite" aria-relevant="additions">
	{#each toasts.items as t (t.id)}
		<div
			class="toast {t.tone}"
			animate:flip={{ duration: reduced ? 0 : 180 }}
			in:fly={{ y: 8, duration: reduced ? 0 : 200 }}
			out:fly={{ y: 8, duration: reduced ? 0 : 150 }}
		>
			<Icon name={icons[t.tone]} size={18} />
			<span class="text">{t.text}</span>
			{#if t.action}
				<button
					type="button"
					class="small"
					onclick={() => {
						toasts.dismiss(t.id);
						t.action?.run();
					}}>{t.action.label}</button
				>
			{/if}
			<button
				type="button"
				class="ghost small icon-only"
				onclick={() => toasts.dismiss(t.id)}
				aria-label="Zamknij"
			>
				<Icon name="x" />
			</button>
		</div>
	{/each}
</div>

<style>
	.toaster {
		position: fixed;
		right: var(--space-4);
		bottom: var(--space-4);
		z-index: 50;
		display: flex;
		flex-direction: column;
		align-items: flex-end;
		gap: var(--space-2);
		width: min(26rem, calc(100vw - 2rem));
		pointer-events: none;
	}
	.toast {
		display: flex;
		align-items: flex-start;
		gap: var(--space-3);
		width: 100%;
		padding: var(--space-3) var(--space-2) var(--space-3) var(--space-4);
		border: 1px solid var(--color-border);
		border-radius: var(--radius-lg);
		background: var(--color-surface);
		color: var(--color-text);
		box-shadow: var(--shadow-lg);
		font-size: 0.9375rem;
		pointer-events: auto;
	}
	.toast > :global(svg) {
		margin-top: 0.125rem;
	}
	.toast.success > :global(svg) {
		color: var(--color-success);
	}
	.toast.error {
		border-color: var(--color-danger-border);
	}
	.toast.error > :global(svg) {
		color: var(--color-danger);
	}
	.toast.info > :global(svg) {
		color: var(--color-primary);
	}
	.text {
		flex: 1;
		padding-top: 0.0625rem;
		text-wrap: pretty;
	}
	.toast button {
		margin: -0.25rem 0;
	}
	@media (max-width: 40rem) {
		.toaster {
			left: var(--space-4);
			right: var(--space-4);
			width: auto;
		}
	}
</style>
