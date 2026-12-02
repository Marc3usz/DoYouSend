<script lang="ts">
	import type { ImportReport } from '$lib/api/recipients';
	import Icon from '$lib/components/Icon.svelte';
	import { duplicateText, fieldErrorText, recipientTypeLabel } from './messages';

	let {
		report,
		saved,
		pageUrl,
		emptyText
	}: {
		report: ImportReport;
		/** True when report is the answer of a save, not of a check. */
		saved: boolean;
		/** The source page of a row (Notion import), shown as a link next to its number. */
		pageUrl?: (row: number) => string | undefined;
		emptyText: string;
	} = $props();

	// The column shows only when the file had preferences, so a plain import stays as it was.
	const hasPreferences = $derived(report.valid.some((v) => v.recipient.contactPreference));
	const preferenceLabels = { email: 'e-mail', sms: 'SMS' } as const;
</script>

{#snippet rowCell(row: number)}
	<td>
		{row}
		{#if pageUrl?.(row)}
			<a class="source" href={pageUrl(row)} target="_blank" rel="noopener noreferrer"
				>otwórz w Notion <Icon name="external-link" size={12} /></a
			>
		{/if}
	</td>
{/snippet}

{#if report.invalid.length > 0}
	<h3 class="bad">Błędne wiersze <span class="count">{report.invalid.length}</span></h3>
	<table>
		<thead><tr><th>Wiersz</th><th>Problem</th></tr></thead>
		<tbody>
			{#each report.invalid as row (row.row)}
				<tr>
					{@render rowCell(row.row)}
					<td>
						<ul>
							{#each row.errors as error (error.field)}
								<li>{fieldErrorText(error)}</li>
							{/each}
						</ul>
					</td>
				</tr>
			{/each}
		</tbody>
	</table>
{/if}

{#if report.duplicates.length > 0}
	<h3 class="warn">Duplikaty <span class="count">{report.duplicates.length}</span></h3>
	<table>
		<thead><tr><th>Wiersz</th><th>Problem</th></tr></thead>
		<tbody>
			{#each report.duplicates as row (row.row)}
				<tr>
					{@render rowCell(row.row)}
					<td>
						{duplicateText(row)}
						{#if row.existingRecipientId}
							— <a href="/odbiorcy/{row.existingRecipientId}">zobacz</a>
						{/if}
					</td>
				</tr>
			{/each}
		</tbody>
	</table>
{/if}

{#if report.valid.length > 0}
	<h3 class="ok">
		{saved ? 'Zapisane wiersze' : 'Poprawne wiersze'}
		<span class="count">{report.valid.length}</span>
	</h3>
	<table>
		<thead>
			<tr
				><th>Wiersz</th><th>Imię</th><th>Nazwisko</th><th>E-mail</th><th>Telefon</th><th>Typ</th><th
					>Klasa</th
				>{#if hasPreferences}<th>Preferencja</th>{/if}</tr
			>
		</thead>
		<tbody>
			{#each report.valid as { row, recipient } (row)}
				<tr>
					{@render rowCell(row)}
					<td>{recipient.firstName}</td>
					<td>{recipient.lastName}</td>
					<td
						>{#if recipient.email}{recipient.email}{:else}<span class="muted">—</span>{/if}</td
					>
					<td
						>{#if recipient.phone}{recipient.phone}{:else}<span class="muted">—</span>{/if}</td
					>
					<td>{recipientTypeLabel(recipient.type)}</td>
					<td>
						{#if recipient.classes.length > 0}{recipient.classes.join(', ')}{:else}<span
								class="muted">—</span
							>{/if}
					</td>
					{#if hasPreferences}
						<td>
							{#if recipient.contactPreference}{preferenceLabels[
									recipient.contactPreference
								]}{:else}<span class="muted">brak</span>{/if}
						</td>
					{/if}
				</tr>
			{/each}
		</tbody>
	</table>
{/if}

{#if report.valid.length + report.invalid.length + report.duplicates.length === 0}
	<div class="empty"><p>{emptyText}</p></div>
{/if}

<style>
	h3 {
		display: flex;
		align-items: center;
		gap: var(--space-2);
		font-size: var(--text-base);
		margin: var(--space-5) 0 var(--space-2);
	}
	h3::before {
		content: '';
		width: 0.5rem;
		height: 0.5rem;
		border-radius: 50%;
		background: var(--color-text-faint);
	}
	h3.ok::before {
		background: var(--color-success);
	}
	h3.bad::before {
		background: var(--color-danger);
	}
	h3.warn::before {
		background: var(--color-warning);
	}
	.count {
		color: var(--color-text-muted);
		font-weight: 400;
		font-variant-numeric: tabular-nums;
	}
	td ul {
		margin: 0;
		padding-left: var(--space-4);
	}
	.source {
		display: inline-flex;
		align-items: center;
		gap: var(--space-1);
		margin-left: var(--space-2);
		font-size: var(--text-sm);
	}
</style>
