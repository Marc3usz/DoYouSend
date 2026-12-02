<script lang="ts">
	import {
		checkImportFile,
		checkNotionImport,
		importFile,
		importFileError,
		importFromNotion,
		notionImportError,
		type ImportReport,
		type NotionImportReport
	} from '$lib/api/recipients';
	import Icon from '$lib/components/Icon.svelte';
	import ReportTables from './ReportTables.svelte';
	import {
		fileErrorText,
		notionErrorInSettings,
		notionErrorText,
		saveErrorText,
		savedSummary,
		type FileErrorText
	} from './messages';

	let file = $state<File | null>(null);
	let checking = $state(false);
	let report = $state<ImportReport | null>(null);
	let reportFileName = $state('');
	let failure = $state<FileErrorText | null>(null);
	let saving = $state(false);
	// True once report is the answer of a save, not of a check.
	let saved = $state(false);

	// The Notion import (ADR-0017) shares the report with the file import:
	// notionReport is set when the report on screen came from Notion.
	let notionReport = $state<NotionImportReport | null>(null);
	let notionBusy = $state<'check' | 'save' | null>(null);
	let failureInSettings = $state(false);
	// Bumped by every action, so a late answer to an older one is dropped.
	let seq = 0;

	const busy = $derived(checking || saving || notionBusy !== null);
	// Where the person is: 1 choose a file, 2 check it, 3 save the valid rows.
	const step = $derived(saved ? 4 : report ? 3 : file ? 2 : 1);
	const steps = ['Wybierz plik', 'Sprawdź', 'Zapisz'];

	let fileInput = $state<HTMLInputElement | null>(null);
	let dragging = $state(false);

	// A file dropped on the zone becomes the input's file, as if picked in the dialog.
	function onDrop(e: DragEvent) {
		e.preventDefault();
		dragging = false;
		const files = e.dataTransfer?.files;
		if (!files || files.length === 0) return;
		if (fileInput) fileInput.files = files;
		selectFile(files[0] ?? null);
	}

	function sizeText(bytes: number): string {
		return bytes < 1024 * 1024
			? `${Math.max(1, Math.round(bytes / 1024))} KB`
			: `${(bytes / 1024 / 1024).toFixed(1).replace('.', ',')} MB`;
	}
	const pageUrls = $derived(new Map(notionReport?.pages.map((p) => [p.row, p.url]) ?? []));

	function clearResult() {
		seq++;
		report = null;
		notionReport = null;
		failure = null;
		failureInSettings = false;
		saved = false;
	}

	// A result on screen always belongs to the currently selected file, so
	// choosing another file (or cancelling the picker) clears it.
	function selectFile(next: File | null) {
		file = next;
		clearResult();
	}

	// The check is triggered by the user, so it runs in the browser (through
	// the /api dev proxy) rather than in a load function.
	async function check(event: SubmitEvent) {
		event.preventDefault();
		const checked = file;
		clearResult();
		const mine = seq;
		if (!checked) {
			failure = fileErrorText({ code: 'missing_file', message: '' });
			return;
		}
		checking = true;
		try {
			const result = await checkImportFile(checked);
			// Drop a late answer for a file that is no longer selected.
			if (file === checked && seq === mine) {
				report = result;
				reportFileName = checked.name;
			}
		} catch (err) {
			if (file === checked && seq === mine) {
				failure = fileErrorText(importFileError(err));
			}
		} finally {
			checking = false;
		}
	}

	// Saving sends the same file again: the backend checks it once more
	// against the stored recipients and stores the valid rows, all or none.
	async function save() {
		const toSave = file;
		if (!toSave || !report) return;
		failure = null;
		const mine = ++seq;
		saving = true;
		try {
			const result = await importFile(toSave);
			if (file === toSave && seq === mine) {
				report = result;
				saved = true;
			}
		} catch (err) {
			if (file === toSave && seq === mine) {
				failure = saveErrorText(importFileError(err));
			}
		} finally {
			saving = false;
		}
	}

	// The Notion database is set in the settings panel; the backend reads it
	// again on every call, so saving may differ from the check if someone
	// edited Notion in between (the report shows what was stored).
	async function runNotion(kind: 'check' | 'save') {
		if (kind === 'check') {
			clearResult();
		} else {
			failure = null;
			failureInSettings = false;
			seq++;
		}
		const mine = seq;
		notionBusy = kind;
		try {
			const result = kind === 'check' ? await checkNotionImport() : await importFromNotion();
			if (seq === mine) {
				report = result;
				notionReport = result;
				saved = kind === 'save';
			}
		} catch (err) {
			if (seq === mine) {
				const body = notionImportError(err);
				failure = notionErrorText(body);
				failureInSettings = notionErrorInSettings(body);
			}
		} finally {
			notionBusy = null;
		}
	}
</script>

<svelte:head>
	<title>Import odbiorców — DoYouSend</title>
</svelte:head>

<a class="back" href="/odbiorcy"><Icon name="arrow-left" /> Odbiorcy</a>
<div class="page-head">
	<div>
		<h1>Import odbiorców</h1>
		<p class="lead">
			Wczytaj wiele osób naraz z arkusza albo z bazy Notion. Najpierw sprawdzasz dane — sprawdzenie
			niczego nie zapisuje
		</p>
	</div>
</div>

<ol class="steps" aria-label="Kroki importu">
	{#each steps as label, i (label)}
		{@const n = i + 1}
		<li
			class:done={step > n}
			class:current={step === n}
			aria-current={step === n ? 'step' : undefined}
		>
			<span class="step-mark" aria-hidden="true">
				{#if step > n}<Icon name="check" size={14} />{:else}{n}{/if}
			</span>
			{label}
		</li>
	{/each}
</ol>

<div class="sources">
	<section class="card" aria-labelledby="file-heading">
		<h2 id="file-heading"><Icon name="file" /> Z pliku CSV lub XLSX</h2>
		<p class="hint">
			Pierwszy wiersz to nagłówek z kolumnami: <strong>imię, nazwisko, e-mail, telefon, typ</strong>
			(rodzic albo uczeń) i opcjonalnie <strong>klasa</strong> (uczeń: jego klasa, rodzic: klasy
			dzieci po przecinku, np. „1B, 3A”) oraz <strong>preferencja</strong> („e-mail”, „SMS” albo puste,
			gdy brak preferencji; bez tej kolumny nikt nie dostaje preferencji). Każda osoba musi mieć e-mail
			lub telefon. CSV w UTF-8, separator przecinek albo średnik.
		</p>

		<form onsubmit={check}>
			<label
				class="dropzone"
				class:dragging
				class:chosen={file !== null}
				for="import-file"
				ondragover={(e) => {
					e.preventDefault();
					dragging = true;
				}}
				ondragleave={() => (dragging = false)}
				ondrop={onDrop}
			>
				<input
					bind:this={fileInput}
					id="import-file"
					class="visually-hidden"
					type="file"
					name="file"
					accept=".csv,.xlsx,text/csv,application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
					onchange={(e) => selectFile(e.currentTarget.files?.[0] ?? null)}
				/>
				<span class="drop-icon" aria-hidden="true">
					<Icon name={file ? 'file-text' : 'upload'} size={20} />
				</span>
				{#if file}
					<span class="drop-text">
						<strong>{file.name}</strong>
						<span class="hint">{sizeText(file.size)} · kliknij, aby wybrać inny plik</span>
					</span>
				{:else}
					<span class="drop-text">
						<strong>Wybierz plik z odbiorcami</strong>
						<span class="hint">albo przeciągnij go tutaj · CSV lub XLSX</span>
					</span>
				{/if}
			</label>
			<button type="submit" class:primary={!report} disabled={busy || !file} aria-busy={checking}>
				{#if checking}<span class="spinner" aria-hidden="true"></span>{:else}<Icon
						name="search"
					/>{/if}
				Sprawdź plik
			</button>
		</form>
	</section>

	<section class="card" aria-labelledby="notion-heading">
		<h2 id="notion-heading"><Icon name="globe" /> Z bazy Notion</h2>
		<p class="hint">
			Wczytuje bazę Notion ustawioną w <a href="/admin/ustawienia">Ustawieniach</a> (token integracji
			i link do bazy). Kolumny jak w pliku; inne nazwy można zmapować w Ustawieniach. Przy każdym wierszu
			jest link do strony w Notion.
		</p>
		<button
			type="button"
			onclick={() => runNotion('check')}
			disabled={busy}
			aria-busy={notionBusy === 'check'}
		>
			{#if notionBusy === 'check'}<span class="spinner" aria-hidden="true"></span>{:else}<Icon
					name="search"
				/>{/if}
			Sprawdź bazę Notion
		</button>
	</section>
</div>

{#if failure}
	<div class="error" role="alert">
		<p>{failure.text}</p>
		{#if failure.detail}
			<p class="detail">Szczegóły: <code>{failure.detail}</code></p>
		{/if}
		{#if failureInSettings}
			<p><a href="/admin/ustawienia">Przejdź do Ustawień</a></p>
		{/if}
	</div>
{/if}

{#if report}
	<section class="result card" aria-labelledby="result-heading" aria-live="polite">
		<div class="result-head">
			<h2 id="result-heading">
				{#if saved}
					Zapisano
				{:else if notionReport}
					Baza Notion ({notionReport.pageCount} stron)
				{:else}
					Plik {reportFileName}
				{/if}
			</h2>
			{#if !saved && report.valid.length > 0}
				<button
					type="button"
					class="primary"
					onclick={() => (notionReport ? runNotion('save') : save())}
					disabled={busy}
					aria-busy={saving || notionBusy === 'save'}
				>
					{#if saving || notionBusy === 'save'}<span class="spinner" aria-hidden="true"
						></span>{:else}<Icon name="check" />{/if}
					Zapisz poprawne wiersze ({report.valid.length})
				</button>
			{/if}
		</div>

		{#if saved}
			<div class="notice" role="status">
				<p>{savedSummary(report)}</p>
				<p><a href="/odbiorcy">Przejdź do listy odbiorców</a></p>
			</div>
		{/if}

		<dl class="figures">
			<div class="ok">
				<dt>{saved ? 'Zapisane' : 'Poprawne'}</dt>
				<dd>{report.valid.length}</dd>
			</div>
			<div class:bad={report.invalid.length > 0}>
				<dt>Błędne</dt>
				<dd>{report.invalid.length}</dd>
			</div>
			<div class:warn={report.duplicates.length > 0}>
				<dt>Duplikaty</dt>
				<dd>{report.duplicates.length}</dd>
			</div>
		</dl>
		{#if !saved && report.invalid.length + report.duplicates.length > 0 && report.valid.length > 0}
			<p class="hint">Błędne wiersze i duplikaty zostaną pominięte — zapiszą się tylko poprawne</p>
		{/if}
	</section>

	<ReportTables
		{report}
		{saved}
		pageUrl={notionReport ? (row) => pageUrls.get(row) : undefined}
		emptyText={notionReport
			? 'Baza Notion ma poprawne kolumny, ale nie zawiera żadnych osób.'
			: 'Plik ma poprawny nagłówek, ale nie zawiera żadnych osób.'}
	/>
{/if}

<style>
	.steps {
		display: flex;
		flex-wrap: wrap;
		gap: var(--space-2) var(--space-5);
		list-style: none;
		padding: 0;
		margin: 0 0 var(--space-5);
		font-size: var(--text-sm);
		color: var(--color-text-muted);
	}
	.steps li {
		display: inline-flex;
		align-items: center;
		gap: var(--space-2);
	}
	.step-mark {
		display: grid;
		place-items: center;
		width: 1.5rem;
		height: 1.5rem;
		border-radius: 50%;
		border: 1px solid var(--color-border-strong);
		background: var(--color-surface);
		font-size: var(--text-xs);
		font-weight: 600;
		font-variant-numeric: tabular-nums;
	}
	.steps li.current {
		color: var(--color-text);
		font-weight: 500;
	}
	.steps li.current .step-mark {
		border-color: var(--color-primary);
		background: var(--color-primary);
		color: var(--color-on-primary);
	}
	.steps li.done .step-mark {
		border-color: var(--color-success-border);
		background: var(--color-success-soft);
		color: var(--color-success);
	}
	.sources {
		display: grid;
		grid-template-columns: minmax(0, 3fr) minmax(0, 2fr);
		gap: var(--space-4);
		align-items: start;
	}
	@media (max-width: 56rem) {
		.sources {
			grid-template-columns: minmax(0, 1fr);
		}
	}
	.card h2 {
		display: flex;
		align-items: center;
		gap: var(--space-2);
		font-size: var(--text-lg);
		margin: 0 0 var(--space-2);
	}
	.card h2 > :global(svg) {
		color: var(--color-text-muted);
	}
	.card > .hint {
		margin-bottom: var(--space-4);
	}
	form {
		display: flex;
		flex-direction: column;
		align-items: flex-start;
		gap: var(--space-3);
	}
	.dropzone {
		display: flex;
		align-items: center;
		gap: var(--space-3);
		width: 100%;
		padding: var(--space-4);
		border: 1px dashed var(--color-border-strong);
		border-radius: var(--radius-lg);
		background: var(--color-surface-muted);
		font-weight: 400;
		cursor: pointer;
		transition:
			border-color var(--dur-fast) var(--ease),
			background-color var(--dur-fast) var(--ease);
	}
	.dropzone:hover,
	.dropzone.dragging {
		border-color: var(--color-primary);
		background: var(--color-primary-soft);
	}
	.dropzone.chosen {
		border-style: solid;
		background: var(--color-surface);
	}
	.dropzone:has(input:focus-visible) {
		outline: 2px solid var(--color-focus);
		outline-offset: 2px;
	}
	.drop-icon {
		display: grid;
		place-items: center;
		width: 2.5rem;
		height: 2.5rem;
		flex: none;
		border-radius: var(--radius);
		background: var(--color-surface);
		border: 1px solid var(--color-border);
		color: var(--color-primary);
	}
	.drop-text {
		display: flex;
		flex-direction: column;
		min-width: 0;
		overflow-wrap: anywhere;
	}
	.drop-text strong {
		font-weight: 500;
	}
	.result {
		margin-top: var(--space-5);
	}
	.result-head {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		justify-content: space-between;
		gap: var(--space-3);
		margin-bottom: var(--space-4);
	}
	.result-head h2 {
		margin: 0;
		overflow-wrap: anywhere;
	}
	.figures {
		display: flex;
		flex-wrap: wrap;
		gap: var(--space-3);
		margin: 0;
	}
	.figures div {
		display: flex;
		flex-direction: column-reverse;
		min-width: 8rem;
		padding: var(--space-3) var(--space-4);
		border: 1px solid var(--color-border);
		border-radius: var(--radius);
		background: var(--color-surface-muted);
	}
	.figures dt {
		font-size: var(--text-sm);
		color: var(--color-text-muted);
	}
	.figures dd {
		margin: 0;
		font-size: var(--text-2xl);
		font-weight: 600;
		line-height: 1.2;
	}
	.figures .ok dd {
		color: var(--color-success);
	}
	.figures .bad dd {
		color: var(--color-danger);
	}
	.figures .warn dd {
		color: var(--color-warning);
	}
	.result > .hint {
		margin: var(--space-3) 0 0;
	}
	.detail {
		font-size: var(--text-sm);
	}
</style>
