<!-- The list of shortcuts, with the switch that turns them off (WCAG 2.1.4). -->
<script lang="ts">
	import Icon from '$lib/components/Icon.svelte';
	import { shortcutHelp } from './shortcuts';

	type Props = { enabled: boolean; onToggle: (on: boolean) => void };
	let { enabled, onToggle }: Props = $props();

	let dialog = $state<HTMLDialogElement | null>(null);

	export function open() {
		if (dialog && !dialog.open) dialog.showModal();
	}
</script>

<dialog
	bind:this={dialog}
	aria-labelledby="shortcuts-title"
	onclick={(e) => e.target === dialog && dialog?.close()}
>
	<div class="panel">
		<header>
			<h2 id="shortcuts-title">Skróty klawiszowe</h2>
			<button
				type="button"
				class="ghost small icon-only"
				aria-label="Zamknij"
				onclick={() => dialog?.close()}><Icon name="x" /></button
			>
		</header>
		<dl>
			{#each shortcutHelp as s (s.text)}
				<dt>
					{#each s.keys as k (k)}<kbd>{k}</kbd>{/each}
				</dt>
				<dd>{s.text}</dd>
			{/each}
		</dl>
		<label>
			<input
				type="checkbox"
				checked={enabled}
				onchange={(e) => onToggle(e.currentTarget.checked)}
			/>
			Używaj skrótów jednoliterowych w tej przeglądarce
		</label>
	</div>
</dialog>

<style>
	dialog {
		width: min(28rem, calc(100vw - 2rem));
		margin: auto;
		padding: 0;
		border: 1px solid var(--color-border);
		border-radius: var(--radius-lg);
		background: var(--color-surface);
		color: var(--color-text);
		box-shadow: var(--shadow-lg);
	}
	dialog::backdrop {
		background: var(--color-backdrop);
	}
	.panel {
		padding: var(--space-5);
	}
	header {
		display: flex;
		align-items: center;
		justify-content: space-between;
	}
	h2 {
		margin: 0;
		font-size: var(--text-lg);
	}
	dl {
		display: grid;
		grid-template-columns: max-content 1fr;
		gap: var(--space-2) var(--space-4);
		margin: var(--space-4) 0;
	}
	dt {
		display: flex;
		gap: var(--space-1);
	}
	dd {
		margin: 0;
	}
	kbd {
		min-width: 1.5rem;
		padding: 0 var(--space-2);
		border: 1px solid var(--color-border-strong);
		border-radius: var(--radius);
		background: var(--color-surface-muted);
		font: inherit;
		font-size: var(--text-sm);
		text-align: center;
	}
	label {
		display: flex;
		align-items: center;
		gap: var(--space-2);
		font-size: var(--text-sm);
	}
</style>
