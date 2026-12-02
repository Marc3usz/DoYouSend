<script lang="ts">
	import type { RecipientCounts } from '$lib/api/recipients';
	import Icon from '$lib/components/Icon.svelte';
	import { coverage, peopleLabel } from './health';

	let { counts }: { counts: RecipientCounts } = $props();

	const rows = $derived(coverage(counts));
	const problems = $derived(counts.noEmail + counts.noPhone);
</script>

<section class="health card" aria-labelledby="health-title">
	<h2 id="health-title">Stan bazy odbiorców</h2>

	<div class="layout">
		<dl class="totals">
			<div>
				<dt>Wszyscy</dt>
				<dd>{counts.total}</dd>
			</div>
			<div>
				<dt><a href="/odbiorcy?type=parent">Rodzice</a></dt>
				<dd>{counts.parents}</dd>
			</div>
			<div>
				<dt><a href="/odbiorcy?type=student">Uczniowie</a></dt>
				<dd>{counts.students}</dd>
			</div>
		</dl>

		<div class="channels">
			{#each rows as row (row.channel)}
				<div class="channel">
					<div class="head">
						<span class="label">
							<Icon name={row.channel === 'email' ? 'mail' : 'smartphone'} />
							{row.label}
						</span>
						<span class="figures">
							<strong>{row.reachable}</strong> z {counts.total} osiągalnych
						</span>
					</div>
					<div
						class="bar"
						role="img"
						aria-label="{row.label}: {row.percent}% odbiorców ma poprawne dane"
					>
						<div class="fill" class:warn={row.missing > 0} style:width="{row.percent}%"></div>
					</div>
					<p class="state">
						{#if row.missing > 0}
							<a href={row.href}>{peopleLabel(row.missing)} do poprawy</a>
						{:else}
							<span class="ok"><Icon name="check" size={14} /> Wszyscy mają poprawne dane</span>
						{/if}
					</p>
				</div>
			{/each}
		</div>
	</div>

	{#if problems > 0}
		<p class="cta">
			<span>Osoby bez kompletu danych nie dostaną wiadomości w jednym z kanałów.</span>
			<a class="button small" href="/odbiorcy/do-poprawy"
				><Icon name="alert-triangle" /> Lista do poprawy</a
			>
		</p>
	{:else if counts.total > 0}
		<p class="cta ok" role="status">
			<Icon name="check-circle" /> Każdy odbiorca ma poprawny e-mail i numer telefonu
		</p>
	{/if}
</section>

<style>
	.health {
		margin-bottom: var(--space-5);
	}
	h2 {
		font-size: var(--text-base);
		margin: 0 0 var(--space-4);
	}
	.layout {
		display: grid;
		grid-template-columns: auto minmax(0, 1fr);
		gap: var(--space-5) var(--space-7);
		align-items: start;
	}
	@media (max-width: 48rem) {
		.layout {
			grid-template-columns: minmax(0, 1fr);
		}
	}
	.totals {
		display: flex;
		flex-wrap: wrap;
		gap: var(--space-2) var(--space-6);
		margin: 0;
	}
	.totals div {
		display: flex;
		flex-direction: column-reverse;
	}
	.totals dt {
		color: var(--color-text-muted);
		font-size: var(--text-sm);
	}
	.totals dt a {
		color: inherit;
	}
	.totals dt a:hover {
		color: var(--color-primary);
	}
	.totals dd {
		margin: 0;
		font-size: var(--text-2xl);
		font-weight: 600;
		line-height: 1.2;
		font-variant-numeric: tabular-nums;
	}
	.channels {
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(14rem, 1fr));
		gap: var(--space-4) var(--space-6);
	}
	.head {
		display: flex;
		flex-wrap: wrap;
		justify-content: space-between;
		align-items: baseline;
		gap: var(--space-1) var(--space-3);
		font-size: var(--text-sm);
		margin-bottom: var(--space-2);
	}
	.label {
		display: inline-flex;
		align-items: center;
		gap: var(--space-2);
		font-weight: 500;
	}
	.label :global(svg) {
		color: var(--color-text-muted);
	}
	.figures {
		color: var(--color-text-muted);
		font-variant-numeric: tabular-nums;
	}
	.figures strong {
		color: var(--color-text);
	}
	.bar {
		height: 0.5rem;
		background: var(--color-surface-sunken);
		border-radius: 999px;
		overflow: hidden;
	}
	.fill {
		height: 100%;
		border-radius: inherit;
		background: var(--color-success);
	}
	.fill.warn {
		background: var(--color-warning);
	}
	.state {
		margin: var(--space-2) 0 0;
		font-size: var(--text-sm);
	}
	.ok {
		display: inline-flex;
		align-items: center;
		gap: var(--space-1);
		color: var(--color-success);
	}
	.cta {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		justify-content: space-between;
		gap: var(--space-2) var(--space-4);
		margin: var(--space-5) 0 0;
		padding-top: var(--space-4);
		border-top: 1px solid var(--color-border);
		font-size: var(--text-sm);
		color: var(--color-text-muted);
	}
	.cta.ok {
		justify-content: flex-start;
		gap: var(--space-2);
		color: var(--color-success);
	}
</style>
