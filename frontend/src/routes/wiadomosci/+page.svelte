<script lang="ts">
	import { tick, untrack } from 'svelte';
	import { beforeNavigate, goto } from '$app/navigation';
	import { page } from '$app/state';
	import { loginHref } from '$lib/access';
	import { sendBatch } from '$lib/api/batches';
	import { sessionExpired } from '$lib/api/client';
	import { resolveSelection, type ResolvedRecipient } from '$lib/api/groups';
	import { previewMessage, type SendEstimate } from '$lib/api/messages';
	import { fixRecipientContact, type RecipientLookup } from '$lib/api/recipients';
	import Icon from '$lib/components/Icon.svelte';
	import RecipientPicker from '$lib/components/RecipientPicker.svelte';
	import { askConfirm, toast } from '$lib/components/feedback.svelte';
	import {
		batchModeText,
		channelModeInline,
		channelModeLabels,
		targetChannels as recipientTargets,
		type ChannelMode
	} from '$lib/format/batches';
	import { addressText, initialSenderId, senderOptionText } from '$lib/format/senders';
	import { costText, partsText, plural, recipientsText, smsText } from './estimate';
	import { estimateWarnings, previewFailureText } from './estimate';
	import { contactFixErrorText, missingChannels, validateContactFixInput } from './fix';
	import { groupSections } from '$lib/format/groups';
	import type { PageProps } from './$types';
	import type { PickedPerson } from './+page.server';
	import {
		canConfirm,
		confirmText,
		draftFingerprint,
		idempotencyFor,
		sendFailureText,
		unknownSelectionIds,
		type DraftSnapshot,
		type IdempotencyState
	} from './send';

	// Wait for a pause in typing before asking the backend again.
	const PREVIEW_DELAY_MS = 300;

	let { data }: PageProps = $props();

	let showCopyBanner = $state(true);

	let subject = $state(untrack(() => data.initialDraft?.subject ?? ''));
	// Sent exactly as typed: the composer never trims or reformats the body.
	let body = $state(untrack(() => data.initialDraft?.body ?? ''));
	let selectedGroupIds = $state<string[]>(untrack(() => data.initialDraft?.groupIds ?? []));
	let selectedRecipients = $state<PickedPerson[]>(
		untrack(() => data.initialDraft?.recipients ?? [])
	);
	const selectedRecipientIds = $derived(selectedRecipients.map((r) => r.id));
	const selectedIdSet = $derived(new Set(selectedRecipientIds));

	let excludedRecipientIds = $state<string[]>(
		untrack(() => data.initialDraft?.excludedRecipientIds ?? [])
	);
	const excludedIdSet = $derived(new Set(excludedRecipientIds));
	let excludedPeople = $state<{ id: string; name: string }[]>(
		untrack(() => data.initialDraft?.excludedPeople ?? [])
	);
	let resolvedRecipients = $state<ResolvedRecipient[]>([]);
	let resolveFailed = $state(false);
	let latestResolve = 0;

	function excludeRecipient(r: ResolvedRecipient) {
		const id = r.recipient.id;
		if (!excludedRecipientIds.includes(id)) {
			excludedRecipientIds = [...excludedRecipientIds, id];
			const name = `${r.recipient.lastName} ${r.recipient.firstName}`.trim() || id;
			excludedPeople = [...excludedPeople.filter((p) => p.id !== id), { id, name }];
		}
	}

	function unexcludeMany(ids: Set<string>) {
		excludedRecipientIds = excludedRecipientIds.filter((x) => !ids.has(x));
		excludedPeople = excludedPeople.filter((p) => !ids.has(p.id));
	}

	function unexcludeRecipient(id: string) {
		excludedRecipientIds = excludedRecipientIds.filter((x) => x !== id);
		excludedPeople = excludedPeople.filter((p) => p.id !== id);
	}

	let refreshTrigger = $state(0);
	let channelMode = $state<ChannelMode>(untrack(() => data.initialDraft?.channelMode ?? 'both'));
	const targetChannels = $derived<('email' | 'sms')[]>(
		channelMode === 'email' ? ['email'] : channelMode === 'sms' ? ['sms'] : ['email', 'sms']
	);
	// "Wedle preferencji": everyone with a preference gets their channel and
	// targetChannels become the backup route for the others.
	let respectPreferences = $state(untrack(() => data.initialDraft?.respectPreferences ?? false));
	// Whether recipients may answer: the school's default, changeable per message.
	let allowReplies = $state(untrack(() => data.replies?.allowRepliesDefault ?? true));
	// Which channels the batch may use at all, for the form, preview and checks.
	const mayEmail = $derived(respectPreferences || channelMode !== 'sms');
	const maySMS = $derived(respectPreferences || channelMode !== 'email');
	const possibleChannels = $derived<('email' | 'sms')[]>(
		respectPreferences ? ['email', 'sms'] : targetChannels
	);
	/** The channels meant for one person in this batch (backend: recipients.TargetChannels). */
	const targetsOf = (inc: ResolvedRecipient) =>
		recipientTargets(
			inc.recipient.contactPreference,
			inc.channels,
			targetChannels,
			respectPreferences
		);

	// The e-mail sender. Without the list (older backend, or it failed) the
	// picker is hidden and the backend uses its default.
	const senderOptions = $derived(data.senders?.items ?? []);
	let senderId = $state<string | undefined>(untrack(() => initialSenderId(data.senders)));
	const showSenderPicker = $derived(senderOptions.length > 0 && mayEmail);
	const chosenSender = $derived(senderOptions.find((o) => o.id === senderId) ?? null);
	// Only sent when an e-mail goes out and the user could choose.
	const requestSenderId = $derived(showSenderPicker ? senderId : undefined);

	function activeNeeds(inc: ResolvedRecipient) {
		const full = missingChannels(inc.channels);
		return {
			needsEmail: targetsOf(inc).includes('email') && full.needsEmail,
			needsPhone: targetsOf(inc).includes('sms') && full.needsPhone
		};
	}

	let fixingRecipientId = $state<string | null>(null);
	let fixEmail = $state('');
	let fixPhone = $state('');
	let fixError = $state<string | null>(null);
	let isFixingSaving = $state(false);
	let fixSuccessMessage = $state<string | null>(null);

	async function startFixing(inc: ResolvedRecipient) {
		fixingRecipientId = inc.recipient.id;
		fixEmail = '';
		fixPhone = '';
		fixError = null;
		fixSuccessMessage = null;
		await tick();
		document.querySelector<HTMLInputElement>(`#fix-${inc.recipient.id} input`)?.focus();
	}

	async function cancelFixing() {
		const id = fixingRecipientId;
		fixingRecipientId = null;
		fixEmail = '';
		fixPhone = '';
		fixError = null;
		await tick();
		if (id) document.querySelector<HTMLButtonElement>(`#fix-open-${id}`)?.focus();
	}

	async function submitFix(inc: ResolvedRecipient) {
		const needs = activeNeeds(inc);
		const valErr = validateContactFixInput({ email: fixEmail, phone: fixPhone }, needs);
		if (valErr) {
			fixError = valErr;
			return;
		}

		const patch: { email?: string; phone?: string } = {};
		if (needs.needsEmail && fixEmail.trim()) patch.email = fixEmail.trim();
		if (needs.needsPhone && fixPhone.trim()) patch.phone = fixPhone.trim();

		isFixingSaving = true;
		fixError = null;
		try {
			await fixRecipientContact(inc.recipient.id, patch);
			const name = `${inc.recipient.firstName} ${inc.recipient.lastName}`.trim();
			fixSuccessMessage = `Uzupełniono dane kontaktowe: ${name}`;
			toast(fixSuccessMessage);
			fixingRecipientId = null;
			fixEmail = '';
			fixPhone = '';
			refreshTrigger++;
		} catch (err) {
			fixError = contactFixErrorText(err);
		} finally {
			isFixingSaving = false;
		}
	}

	// People who will not get the message on every channel meant for them.
	const incompleteRecipients = $derived(
		resolvedRecipients.filter((r) => targetsOf(r).some((c) => !r.channels.includes(c)))
	);
	// Who among the selected has a preference, so the sender sees what the mode changes.
	const preferenceCounts = $derived.by(() => {
		const counts = { email: 0, sms: 0, none: 0 };
		for (const r of resolvedRecipients) counts[r.recipient.contactPreference ?? 'none']++;
		return counts;
	});

	let estimate = $state<SendEstimate | null>(null);
	let failure = $state<string | null>(null);
	let counting = $state(false);
	let latestRequest = 0;

	// The final confirmation (POST /batches). While it is open the draft is frozen,
	// so the sender confirms exactly what the summary shows.
	let confirming = $state(false);
	let sending = $state(false);
	let sendFailure = $state<string | null>(null);
	// The same draft keeps its key across openings of the confirmation, so a
	// confirmation repeated after a network error cannot send a second batch.
	let idempotency: IdempotencyState | null = null;
	let nextButton = $state<HTMLButtonElement | null>(null);
	let confirmHeading = $state<HTMLHeadingElement | null>(null);

	const ready = $derived(
		canConfirm(subject, estimate, counting, possibleChannels) && failure === null
	);

	function currentDraft(): DraftSnapshot {
		return {
			subject,
			body,
			channels: targetChannels,
			respectPreferences,
			senderId: requestSenderId,
			allowReplies,
			selection: {
				groupIds: selectedGroupIds,
				recipientIds: selectedRecipientIds,
				excludedRecipientIds
			}
		};
	}

	// Leaving with unsent changes asks first; the draft lives only in this page.
	const startFingerprint = untrack(() => draftFingerprint(currentDraft()));
	let sent = false;
	const unsaved = $derived(
		draftFingerprint(currentDraft()) !== startFingerprint &&
			(subject.trim() !== '' ||
				body.trim() !== '' ||
				selectedGroupIds.length > 0 ||
				selectedRecipients.length > 0)
	);
	// Set once the sender agreed to leave, so the navigation we start again passes.
	let leaving = false;
	beforeNavigate(({ cancel, willUnload, to }) => {
		if (sent || leaving || !unsaved) return;
		// On a reload or tab close the browser shows its own question.
		if (willUnload) return cancel();
		// Our dialog is asynchronous: stop this navigation and start it again on "yes".
		cancel();
		if (!to) return;
		const target = to.url;
		void askConfirm({
			title: 'Opuścić stronę bez wysyłania?',
			message: 'Wiadomość nie została wysłana. Treść i wybór odbiorców przepadną.',
			confirmLabel: 'Opuść stronę',
			cancelLabel: 'Zostań',
			tone: 'danger'
		}).then((ok) => {
			if (!ok) return;
			leaving = true;
			void goto(target).finally(() => (leaving = false));
		});
	});

	// The final confirmation is a modal: the page behind it cannot change.
	let confirmDialog = $state<HTMLDialogElement | null>(null);
	$effect(() => {
		if (!confirmDialog) return;
		if (confirming && !confirmDialog.open) confirmDialog.showModal();
		else if (!confirming && confirmDialog.open) confirmDialog.close();
	});

	// {{imie}} and {{nazwisko}} go in at the cursor; the rest of the body stays as typed.
	let bodyEl = $state<HTMLTextAreaElement | null>(null);
	async function insertPlaceholder(token: string) {
		const el = bodyEl;
		const start = el?.selectionStart ?? body.length;
		const end = el?.selectionEnd ?? body.length;
		body = body.slice(0, start) + token + body.slice(end);
		await tick();
		el?.focus();
		el?.setSelectionRange(start + token.length, start + token.length);
	}

	const sections = $derived(groupSections(data.groups));
	let groupFilter = $state('');
	const groupQuery = $derived(groupFilter.trim().toLocaleLowerCase('pl'));
	const showGroup = (name: string) =>
		groupQuery === '' || name.toLocaleLowerCase('pl').includes(groupQuery);
	const shownClasses = $derived(
		sections.classes.filter((row) => groupQuery === '' || showGroup(row.className))
	);
	const selectedGroupMembers = $derived(
		data.groups
			.filter((g) => selectedGroupIds.includes(g.id))
			.reduce((sum, g) => sum + g.memberCount, 0)
	);

	async function openConfirmation() {
		idempotency = idempotencyFor(idempotency, currentDraft());
		sendFailure = null;
		confirming = true;
		await tick();
		confirmHeading?.focus();
	}

	async function closeConfirmation() {
		if (sending) return;
		confirming = false;
		sendFailure = null;
		await tick();
		nextButton?.focus();
	}

	function togglePeople(people: RecipientLookup[], selected: boolean) {
		if (selected) {
			const known = new Set(selectedRecipients.map((r) => r.id));
			selectedRecipients = [
				...selectedRecipients,
				...people
					.filter((r) => !known.has(r.id))
					.map((r) => ({ id: r.id, firstName: r.firstName, lastName: r.lastName }))
			];
		} else {
			const drop = new Set(people.map((r) => r.id));
			selectedRecipients = selectedRecipients.filter((r) => !drop.has(r.id));
		}
	}

	function removePerson(id: string) {
		selectedRecipients = selectedRecipients.filter((x) => x.id !== id);
	}

	async function send() {
		const draft = currentDraft();
		idempotency = idempotencyFor(idempotency, draft);
		sending = true;
		sendFailure = null;
		try {
			const batch = await sendBatch(
				{
					subject: draft.subject,
					body: draft.body,
					channels: [...draft.channels],
					...(draft.respectPreferences ? { respectPreferences: true } : {}),
					...(draft.senderId ? { senderId: draft.senderId } : {}),
					...(draft.allowReplies !== undefined ? { allowReplies: draft.allowReplies } : {}),
					selection: {
						groupIds: [...draft.selection.groupIds],
						recipientIds: [...draft.selection.recipientIds],
						excludedRecipientIds: [...draft.selection.excludedRecipientIds]
					}
				},
				idempotency.key
			);
			sent = true;
			await goto(`/historia/${batch.id}`);
		} catch (err) {
			sendFailure = sendFailureText(err);
			// Drop what no longer exists so the next confirmation can go through.
			const gone = new Set(unknownSelectionIds(err));
			if (gone.size > 0) {
				selectedGroupIds = selectedGroupIds.filter((id) => !gone.has(id));
				selectedRecipients = selectedRecipients.filter((r) => !gone.has(r.id));
				unexcludeMany(gone);
			}
		} finally {
			sending = false;
		}
	}

	const warnings = $derived(
		estimate ? estimateWarnings(estimate, possibleChannels, respectPreferences) : []
	);
	// Names of the people whose body could not be filled in, from the resolved list.
	const renderFailedNames = $derived.by(() => {
		const byId = new Map(resolvedRecipients.map((r) => [r.recipient.id, r.recipient]));
		return (estimate?.renderFailedIds ?? []).map((id) => {
			const r = byId.get(id);
			const name = r ? `${r.lastName} ${r.firstName}`.trim() : '';
			return { id, name: name || `Osoba bez imienia i nazwiska (${id.slice(0, 8)}…)` };
		});
	});
	const hasRecipients = $derived((estimate?.recipientCount ?? 0) > 0);
	const hasSelection = $derived(selectedGroupIds.length > 0 || selectedRecipients.length > 0);
	// Counts and cost are only meaningful once the body renders for the recipients.
	const renders = $derived(
		estimate !== null && estimate.template.parts > 0 && estimate.unknownPlaceholders.length === 0
	);

	$effect(() => {
		if (refreshTrigger < 0) return;
		// The subject does not change the estimate, so typing it triggers no request.
		const draft = {
			subject: untrack(() => subject),
			body,
			channels: targetChannels,
			...(respectPreferences ? { respectPreferences: true } : {}),
			selection: {
				groupIds: [...selectedGroupIds],
				recipientIds: [...selectedRecipientIds],
				excludedRecipientIds: [...excludedRecipientIds]
			}
		};
		const request = ++latestRequest;
		counting = true;
		const timer = setTimeout(async () => {
			try {
				const result = await previewMessage(draft);
				// Drop a late answer for a draft that has changed since.
				if (request === latestRequest) {
					estimate = result;
					failure = null;
				}
			} catch (err) {
				if (sessionExpired(err)) return void goto(loginHref(page.url.pathname, page.url.search));
				if (request === latestRequest) failure = previewFailureText(err);
			} finally {
				if (request === latestRequest) counting = false;
			}
		}, PREVIEW_DELAY_MS);
		return () => clearTimeout(timer);
	});

	$effect(() => {
		if (refreshTrigger < 0) return;
		const sel = {
			groupIds: [...selectedGroupIds],
			recipientIds: [...selectedRecipientIds],
			excludedRecipientIds: [...excludedRecipientIds]
		};
		if (sel.groupIds.length === 0 && sel.recipientIds.length === 0) {
			resolvedRecipients = [];
			resolveFailed = false;
			return;
		}
		const req = ++latestResolve;
		const timer = setTimeout(async () => {
			try {
				const res = await resolveSelection(sel);
				if (req === latestResolve) {
					resolvedRecipients = res.recipients;
					resolveFailed = false;
				}
			} catch {
				// Keep the last list rather than hide the people with missing data.
				if (req === latestResolve) resolveFailed = true;
			}
		}, PREVIEW_DELAY_MS);
		return () => clearTimeout(timer);
	});
</script>

<svelte:head>
	<title>Nowa wiadomość — DoYouSend</title>
</svelte:head>

<div class="page-head">
	<div>
		<h1>Nowa wiadomość</h1>
		<p class="lead">
			Jedna treść trafia do odbiorców e-mailem i SMS-em, wszędzie dokładnie taka sama. Temat dotyczy
			tylko e-maila, więc wszystko, co ważne, wpisz w treść.
		</p>
	</div>
</div>

{#if data.copyFailed}
	<p class="alert-warning" role="status">
		Nie udało się wczytać wysyłki do skopiowania — mogła nie istnieć albo nie masz do niej dostępu.
		Zaczynasz od pustej wiadomości.
	</p>
{:else if data.copiedBatchSubject !== null && showCopyBanner}
	<aside class="alert copy-banner" role="status" aria-label="Informacja o załadowaniu kopii">
		<p>
			Załadowano treść, kanały i odbiorców z wcześniejszej wysyłki{#if data.copiedBatchSubject}:
				<strong>{data.copiedBatchSubject}</strong>{/if}.
			{#if data.initialDraft && data.initialDraft.skippedGroups.length > 0}
				Pominięto grupy, które już nie istnieją: {data.initialDraft.skippedGroups.join(', ')}.
			{/if}
		</p>
		<button
			type="button"
			class="ghost small icon-only dismiss"
			onclick={() => (showCopyBanner = false)}
			aria-label="Zamknij powiadomienie"
		>
			<Icon name="x" />
		</button>
	</aside>
{/if}

<div class="composer">
	<form class="draft" onsubmit={(e) => e.preventDefault()}>
		<fieldset class="frozen" disabled={confirming}>
			<!-- 1. Channels and sender -->
			<section class="step card" aria-labelledby="step-channels">
				<header class="step-head">
					<span class="step-no" aria-hidden="true">1</span>
					<h2 id="step-channels">Jak wysłać</h2>
				</header>

				<div class="tabs mode-switch" role="group" aria-label="Kto jakim kanałem">
					<button
						type="button"
						aria-pressed={!respectPreferences}
						onclick={() => (respectPreferences = false)}
					>
						<Icon name="users" /> Wszyscy tak samo
					</button>
					<button
						type="button"
						aria-pressed={respectPreferences}
						onclick={() => (respectPreferences = true)}
					>
						<Icon name="user" /> Wedle preferencji odbiorców
					</button>
				</div>
				{#if respectPreferences}
					<div class="mode-hint">
						<p class="hint">
							Osoba z zapisaną preferencją dostanie wiadomość tylko swoim kanałem, a gdy nie ma do
							niego danych, drugim. Poniżej wybierz drogę dla osób bez preferencji.
						</p>
						{#if resolvedRecipients.length > 0}
							<p class="pref-counts">
								<span
									><Icon name="mail" /> woli e-mail: <strong>{preferenceCounts.email}</strong></span
								>
								<span
									><Icon name="smartphone" /> woli SMS:
									<strong>{preferenceCounts.sms}</strong></span
								>
								<span>bez preferencji: <strong>{preferenceCounts.none}</strong></span>
							</p>
						{/if}
						<p class="group-kind" id="fallback-label">Osoby bez preferencji dostaną</p>
					</div>
				{/if}

				<div
					class="channel-mode-group"
					role="radiogroup"
					aria-labelledby={respectPreferences ? 'fallback-label' : 'step-channels'}
				>
					<label class="channel-option" class:selected={channelMode === 'both'}>
						<input type="radio" name="channelMode" value="both" bind:group={channelMode} />
						<span class="channel-icons" aria-hidden="true">
							<Icon name="mail" size={18} /><Icon name="smartphone" size={18} />
						</span>
						<span class="channel-text">
							<strong>{channelModeLabels.both}</strong>
							<span>Dwa kanały jednocześnie, zalecane</span>
						</span>
					</label>
					<label class="channel-option" class:selected={channelMode === 'email'}>
						<input type="radio" name="channelMode" value="email" bind:group={channelMode} />
						<span class="channel-icons" aria-hidden="true"><Icon name="mail" size={18} /></span>
						<span class="channel-text">
							<strong>{channelModeLabels.email}</strong>
							<span>Bez kosztu SMS, wysyłka jednokanałowa</span>
						</span>
					</label>
					<label class="channel-option" class:selected={channelMode === 'sms'}>
						<input type="radio" name="channelMode" value="sms" bind:group={channelMode} />
						<span class="channel-icons" aria-hidden="true"
							><Icon name="smartphone" size={18} /></span
						>
						<span class="channel-text">
							<strong>{channelModeLabels.sms}</strong>
							<span>Tylko na telefon, wysyłka jednokanałowa</span>
						</span>
					</label>
				</div>

				{#if showSenderPicker}
					<div class="field">
						<label for="sender">Nadawca e-maila</label>
						<select id="sender" name="sender" bind:value={senderId} aria-describedby="sender-hint">
							{#each senderOptions as option (option.id)}
								<option value={option.id} disabled={!option.usable}
									>{senderOptionText(option)}</option
								>
							{/each}
						</select>
						<p id="sender-hint" class="hint">
							Adres, z którego odbiorcy dostaną e-mail. Wyszarzone adresy nie są jeszcze gotowe do
							wysyłki.
						</p>
					</div>
				{/if}

				<div class="field replies">
					<label class="check">
						<input type="checkbox" bind:checked={allowReplies} aria-describedby="replies-hint" />
						Odbiorcy mogą odpowiedzieć
					</label>
					<p id="replies-hint" class="hint">
						{#if !allowReplies}
							Odpowiedzi nie trafią do aplikacji{maySMS
								? '; SMS wyjdzie z nazwy nadawcy, bez możliwości odpowiedzi'
								: ''}.
						{:else if data.replies && !data.replies.smsReplies && maySMS && (!mayEmail || !data.replies.emailReplies)}
							Na SMS nie da się odpowiedzieć — szkoła nie ma skonfigurowanego numeru do odpowiedzi.
							{mayEmail ? 'Odpowiedzi e-mail trafią prosto do skrzynki nadawcy.' : ''}
						{:else}
							Odpowiedzi trafią do Twojej
							<a href="/skrzynka">Skrzynki</a>{data.replies &&
							mayEmail &&
							!data.replies.emailReplies
								? ' (SMS); odpowiedzi e-mail — prosto do skrzynki nadawcy'
								: ''}{data.replies && maySMS && !data.replies.smsReplies
								? ' (e-mail); na SMS nie da się odpowiedzieć'
								: ''}.
						{/if}
					</p>
				</div>
			</section>

			<!-- 2. Subject and body -->
			<section class="step card" aria-labelledby="step-body">
				<header class="step-head">
					<span class="step-no" aria-hidden="true">2</span>
					<h2 id="step-body">Treść</h2>
				</header>

				<div class="field">
					{#if mayEmail}
						<label for="subject">Temat e-maila</label>
						<input
							id="subject"
							name="subject"
							type="text"
							bind:value={subject}
							autocomplete="off"
							placeholder="np. Zebranie z rodzicami w czwartek"
						/>
					{:else}
						<label for="subject">
							Temat e-maila <span class="hint">niewymagany przy wysyłce tylko SMS</span>
						</label>
						<input
							id="subject"
							name="subject"
							type="text"
							bind:value={subject}
							placeholder="Opcjonalny, pojawi się tylko w historii"
							autocomplete="off"
						/>
					{/if}
				</div>

				<div class="field">
					<div class="body-label">
						<label for="body">Treść wiadomości</label>
						<span class="insert" role="group" aria-label="Wstaw dane odbiorcy">
							<span class="hint">Wstaw:</span>
							<button
								type="button"
								class="small"
								onclick={() => insertPlaceholder('{{imie}}')}
								title="Każdy odbiorca zobaczy tu swoje imię"
							>
								<Icon name="plus" /> imię
							</button>
							<button
								type="button"
								class="small"
								onclick={() => insertPlaceholder('{{nazwisko}}')}
								title="Każdy odbiorca zobaczy tu swoje nazwisko"
							>
								<Icon name="plus" /> nazwisko
							</button>
						</span>
					</div>
					<textarea
						id="body"
						name="body"
						rows="7"
						bind:value={body}
						bind:this={bodyEl}
						aria-describedby="body-meter body-hint"
						placeholder="Napisz komunikat. To samo trafi w e-mailu i w SMS-ie."
					></textarea>
					<!-- One line, always there: the numbers change, the layout does not. -->
					<p id="body-meter" class="meter" aria-live="polite">
						{#if !maySMS}
							<Icon name="mail" /> Tylko e-mail, bez kosztu SMS
						{:else if estimate && estimate.template.parts > 0}
							<Icon name="smartphone" />
							<span
								><strong>{smsText(estimate.template.parts)}</strong> na odbiorcę · długość {estimate
									.template.units} · {estimate.template.encoding === 'UCS2'
									? 'UCS-2'
									: 'GSM-7'}</span
							>
							{#if counting}<span class="spinner faint"></span>{/if}
						{:else if counting && body.trim() !== ''}
							<span class="spinner faint"></span> Liczę SMS-y…
						{:else}
							<Icon name="smartphone" /> Wpisz treść, żeby zobaczyć liczbę SMS-ów
						{/if}
					</p>
					{#if maySMS && estimate?.template.encoding === 'UCS2'}
						<p class="hint">
							Polskie litery lub emoji wymuszają kodowanie UCS-2: 70 znaków w jednym SMS-ie zamiast
							160. Treść zostanie wysłana bez zmian.
						</p>
					{/if}
					<p id="body-hint" class="hint">
						<code>{'{{imie}}'}</code> i <code>{'{{nazwisko}}'}</code> każdy odbiorca dostanie ze swoimi
						danymi, tak samo w e-mailu i w SMS-ie.
					</p>
				</div>

				{#if body.trim() !== ''}
					<!-- The moment of the screen: the same words, as they will arrive. -->
					<div class="preview" class:single={!(mayEmail && maySMS)} aria-label="Podgląd wiadomości">
						<div class="preview-head">
							<span>Podgląd</span>
							{#if estimate?.sampleRecipientName}
								<span class="hint">dla: <strong>{estimate.sampleRecipientName}</strong></span>
							{/if}
						</div>
						<div class="preview-pair">
							{#if mayEmail}
								<article class="mail" aria-label="E-mail">
									<div class="mail-meta">
										<span class="mail-row">
											<span class="k">Od</span>
											<span class="v"
												>{chosenSender ? addressText(chosenSender) : 'adres szkoły'}</span
											>
										</span>
										<span class="mail-row">
											<span class="k">Temat</span>
											<span class="v" class:empty-subject={!subject.trim()}
												>{subject.trim() || 'bez tematu'}</span
											>
										</span>
									</div>
									<div class="mail-body">{estimate?.sampleBody || body}</div>
								</article>
							{/if}
							{#if maySMS}
								<article class="phone" aria-label="SMS">
									<div class="phone-top" aria-hidden="true"></div>
									<div class="phone-from">SMS</div>
									<div class="bubble">{estimate?.sampleBody || body}</div>
								</article>
							{/if}
						</div>
					</div>
				{/if}
			</section>

			<!-- 3. Recipients -->
			<section class="step card" aria-labelledby="step-recipients">
				<header class="step-head">
					<span class="step-no" aria-hidden="true">3</span>
					<h2 id="step-recipients">Odbiorcy</h2>
					{#if selectedGroupIds.length + selectedRecipients.length > 0}
						<span class="badge info head-badge">
							{#if selectedGroupIds.length > 0}grupy: {selectedGroupIds.length}{/if}{#if selectedGroupIds.length > 0 && selectedRecipients.length > 0},
							{/if}{#if selectedRecipients.length > 0}osoby: {selectedRecipients.length}{/if}
						</span>
					{/if}
				</header>

				{#if data.groupsFailed}
					<p class="error" role="alert">Nie udało się wczytać listy grup. Odśwież stronę.</p>
				{:else if data.groups.length === 0}
					<p class="hint">Nie ma jeszcze żadnych grup.</p>
				{:else}
					<div class="groups-head">
						<h3 class="sub-heading">Grupy</h3>
						{#if data.groups.length > 8}
							<label class="search-field group-search">
								<span class="visually-hidden">Szukaj grupy lub klasy</span>
								<Icon name="search" />
								<input
									type="search"
									bind:value={groupFilter}
									placeholder="Szukaj grupy lub klasy"
									autocomplete="off"
									onkeydown={(e) => e.key === 'Enter' && e.preventDefault()}
								/>
							</label>
						{/if}
					</div>

					{#if sections.builtIn.some((g) => showGroup(g.name))}
						<ul class="picks">
							{#each sections.builtIn.filter((g) => showGroup(g.name)) as group (group.id)}
								<li>
									<label class="pick">
										<input type="checkbox" value={group.id} bind:group={selectedGroupIds} />
										<span class="pick-name">{group.name}</span>
										<span class="pick-count">{group.memberCount}</span>
									</label>
								</li>
							{/each}
						</ul>
					{/if}

					{#if shownClasses.length > 0}
						<div class="classes">
							<p class="group-kind">Klasy</p>
							<ul class="class-rows">
								{#each shownClasses as row (row.className)}
									<li>
										<span class="class-name">{row.className}</span>
										{#if row.students}
											<label class="pick" title={row.students.name}>
												<input
													type="checkbox"
													value={row.students.id}
													bind:group={selectedGroupIds}
												/>
												<span class="pick-name">uczniowie</span>
												<span class="pick-count">{row.students.memberCount}</span>
											</label>
										{/if}
										{#if row.parents}
											<label class="pick" title={row.parents.name}>
												<input
													type="checkbox"
													value={row.parents.id}
													bind:group={selectedGroupIds}
												/>
												<span class="pick-name">rodzice</span>
												<span class="pick-count">{row.parents.memberCount}</span>
											</label>
										{/if}
									</li>
								{/each}
							</ul>
						</div>
					{/if}

					{#if sections.custom.some((g) => showGroup(g.name))}
						<div class="group-section">
							<p class="group-kind">Grupy własne</p>
							<ul class="picks">
								{#each sections.custom.filter((g) => showGroup(g.name)) as group (group.id)}
									<li>
										<label class="pick">
											<input type="checkbox" value={group.id} bind:group={selectedGroupIds} />
											<span class="pick-name">{group.name}</span>
											<span class="pick-count">{group.memberCount}</span>
										</label>
									</li>
								{/each}
							</ul>
						</div>
					{/if}

					{#if groupQuery !== '' && !data.groups.some( (g) => showGroup(g.name) ) && shownClasses.length === 0}
						<p class="hint">Żadna grupa nie pasuje do „{groupFilter.trim()}”.</p>
					{/if}

					<p class="hint">
						{#if selectedGroupIds.length > 0}
							Zaznaczone grupy liczą razem {recipientsText(selectedGroupMembers)}; osoba w kilku
							grupach dostanie wiadomość tylko raz.
						{:else}
							Osoba w kilku zaznaczonych grupach dostanie wiadomość tylko raz.
						{/if}
					</p>
				{/if}

				<h3 class="sub-heading mt-section">Pojedyncze osoby</h3>
				{#if selectedRecipients.length > 0}
					<ul class="chips" aria-label="Wybrane osoby">
						{#each selectedRecipients as r (r.id)}
							<li class="chip" class:excluded={excludedIdSet.has(r.id)}>
								<span class="chip-name">{r.lastName} {r.firstName}</span>
								{#if excludedIdSet.has(r.id)}
									<small>wykluczona</small>
									<button type="button" class="link" onclick={() => unexcludeRecipient(r.id)}
										>przywróć</button
									>
								{/if}
								<button
									type="button"
									class="chip-remove"
									onclick={() => removePerson(r.id)}
									aria-label={`Usuń ${r.firstName} ${r.lastName}`}
									><Icon name="x" size={14} /></button
								>
							</li>
						{/each}
					</ul>
				{/if}

				<details class="person-picker" open={selectedRecipients.length > 0}>
					<summary>Wybierz osoby z listy odbiorców</summary>
					<RecipientPicker
						initial={data.people}
						pageSize={data.pickerPageSize}
						selectedIds={selectedIdSet}
						ontoggle={togglePeople}
						caption="Odbiorcy do wyboru"
						markedIds={excludedIdSet}
						markedLabel="wykluczona z wysyłki"
						reloadKey={refreshTrigger}
					/>
				</details>

				{#if resolveFailed}
					<div class="alert-warning" role="alert">
						<p>
							Nie udało się sprawdzić danych kontaktowych wybranych osób, więc lista osób z brakami
							może być nieaktualna.
						</p>
						<button type="button" class="small" onclick={() => refreshTrigger++}>
							<Icon name="refresh" /> Sprawdź ponownie
						</button>
					</div>
				{/if}

				{#if incompleteRecipients.length > 0}
					<div class="incomplete-section">
						<h3 class="incomplete-heading">
							<Icon name="alert-triangle" />
							{#if !respectPreferences && channelMode === 'email'}
								Osoby bez adresu e-mail ({incompleteRecipients.length})
							{:else if !respectPreferences && channelMode === 'sms'}
								Osoby bez numeru telefonu ({incompleteRecipients.length})
							{:else}
								Osoby z niepełnymi danymi kontaktowymi ({incompleteRecipients.length})
							{/if}
						</h3>
						<p class="hint">
							{#if !respectPreferences && channelMode === 'email'}
								Te osoby nie mają adresu e-mail, więc nie dostaną tej wiadomości. Uzupełnij adres
								albo wyklucz je z wysyłki.
							{:else if !respectPreferences && channelMode === 'sms'}
								Te osoby nie mają numeru telefonu, więc nie dostaną tej wiadomości. Uzupełnij numer
								albo wyklucz je z wysyłki.
							{:else}
								Te osoby nie mają kompletu danych kontaktowych. Możesz uzupełnić dane albo wykluczyć
								je z wysyłki. Jeśli nic nie zrobisz, dostaną wiadomość tylko dostępnym kanałem, a
								wysyłka do nich zostanie oznaczona jako częściowa.
							{/if}
						</p>
						<ul class="incomplete-list">
							{#each incompleteRecipients as inc (inc.recipient.id)}
								{@const needs = activeNeeds(inc)}
								<li>
									<div class="inc-row">
										<div class="inc-details">
											<strong>{inc.recipient.lastName} {inc.recipient.firstName}</strong>
											<span class="badge warning">
												{#if inc.channels.length === 0}
													brak e-maila i telefonu
												{:else if needs.needsEmail}
													brak e-maila
												{:else if needs.needsPhone}
													brak telefonu
												{/if}
											</span>
										</div>
										<div class="inc-actions">
											<button
												type="button"
												id="fix-open-{inc.recipient.id}"
												class="small"
												aria-expanded={fixingRecipientId === inc.recipient.id}
												onclick={() => startFixing(inc)}
											>
												<Icon name="pencil" /> Popraw dane
											</button>
											<button
												type="button"
												class="small ghost"
												onclick={() => excludeRecipient(inc)}
											>
												<Icon name="user-x" /> Wyklucz
											</button>
										</div>
									</div>

									{#if fixingRecipientId === inc.recipient.id}
										<div class="fix-form" id="fix-{inc.recipient.id}">
											<div class="fix-heading">
												Uzupełnij brakujące dane: <strong
													>{inc.recipient.firstName} {inc.recipient.lastName}</strong
												>
											</div>
											{#if fixError}
												<div class="error" role="alert" id="fix-error-{inc.recipient.id}">
													{fixError}
												</div>
											{/if}
											<div class="fix-inputs">
												{#if needs.needsEmail}
													<label class="field">
														<span>Adres e-mail</span>
														<input
															type="email"
															placeholder="np. jan.kowalski@example.test"
															bind:value={fixEmail}
															disabled={isFixingSaving}
															aria-invalid={fixError ? 'true' : undefined}
															aria-describedby={fixError
																? `fix-error-${inc.recipient.id}`
																: undefined}
															onkeydown={(e) => {
																if (e.key === 'Enter') {
																	e.preventDefault();
																	void submitFix(inc);
																}
															}}
														/>
													</label>
												{/if}
												{#if needs.needsPhone}
													<label class="field">
														<span>Numer telefonu</span>
														<input
															type="tel"
															placeholder="np. +48 500 100 101"
															bind:value={fixPhone}
															disabled={isFixingSaving}
															aria-invalid={fixError ? 'true' : undefined}
															aria-describedby={fixError
																? `fix-error-${inc.recipient.id}`
																: undefined}
															onkeydown={(e) => {
																if (e.key === 'Enter') {
																	e.preventDefault();
																	void submitFix(inc);
																}
															}}
														/>
													</label>
												{/if}
											</div>
											<div class="fix-buttons">
												<button
													type="button"
													class="primary small"
													disabled={isFixingSaving}
													aria-busy={isFixingSaving}
													onclick={() => submitFix(inc)}
												>
													{#if isFixingSaving}<span class="spinner"></span> Zapisuję…{:else}Zapisz{/if}
												</button>
												<button
													type="button"
													class="small ghost"
													disabled={isFixingSaving}
													onclick={cancelFixing}
												>
													Anuluj
												</button>
											</div>
										</div>
									{/if}
								</li>
							{/each}
						</ul>
					</div>
				{/if}

				{#if excludedRecipientIds.length > 0}
					<div class="excluded-section">
						<h3 class="sub-heading">Wykluczeni z tej wysyłki ({excludedRecipientIds.length})</h3>
						<ul class="chips">
							{#each excludedRecipientIds as id (id)}
								{@const person = excludedPeople.find((p) => p.id === id)}
								{@const displayName = person?.name ?? `Osoba spoza listy (${id.slice(0, 8)}…)`}
								<li class="chip chip-excluded">
									<span class="chip-name">{displayName}</span>
									<button
										type="button"
										class="chip-remove"
										onclick={() => unexcludeRecipient(id)}
										title="Przywróć odbiorcę do wysyłki"
										aria-label={`Przywróć ${displayName}`}
										><Icon name="rotate-ccw" size={14} /></button
									>
								</li>
							{/each}
						</ul>
					</div>
				{/if}
			</section>
		</fieldset>
	</form>

	<aside class="summary" aria-labelledby="summary-heading" aria-busy={counting}>
		<div class="summary-head">
			<h2 id="summary-heading">Podsumowanie</h2>
			{#if counting}<span class="spinner faint" aria-hidden="true"></span>{/if}
		</div>

		{#if failure}
			<p class="error" role="alert">{failure}</p>
		{/if}

		{#if estimate}
			<div aria-live="polite">
				{#if hasRecipients}
					<div class="total">
						<span class="total-n">{estimate.recipientCount}</span>
						<span class="total-label"
							>{plural(estimate.recipientCount, 'odbiorca', 'odbiorców', 'odbiorców')}</span
						>
					</div>
					<dl>
						{#if renders}
							{#if mayEmail}
								<dt><Icon name="mail" /> E-maile</dt>
								<dd>{estimate.emailCount}</dd>
							{/if}
							{#if maySMS}
								<dt><Icon name="smartphone" /> SMS-y do</dt>
								<dd>{recipientsText(estimate.smsCount)}</dd>
								{#if estimate.smsCount > 0}
									<dt>Części SMS na odbiorcę</dt>
									<dd>{partsText(estimate.minPartsPerRecipient, estimate.maxPartsPerRecipient)}</dd>
								{/if}
								<dt>Łącznie</dt>
								<dd>{smsText(estimate.totalSmsParts)}</dd>
								<dt class="cost">Szacowany koszt</dt>
								<dd class="cost">{costText(estimate.costMilli)}</dd>
							{:else}
								<dt>Koszt SMS</dt>
								<dd>brak</dd>
							{/if}
						{:else}
							<dt class="pending-row">Liczba wiadomości i koszt pojawią się po wpisaniu treści</dt>
						{/if}
					</dl>
				{:else}
					<div class="total none">
						<span class="total-n">0</span>
						<span class="total-label">odbiorców</span>
					</div>
					<p class="hint">
						{hasSelection
							? 'Wybrane grupy i osoby nie dają teraz żadnego odbiorcy.'
							: 'Zaznacz grupy albo osoby w kroku 3.'}
					</p>
				{/if}

				{#if warnings.length > 0}
					<ul class="warnings">
						{#each warnings as warning (warning)}
							<li><Icon name="alert-triangle" /> <span>{warning}</span></li>
						{/each}
					</ul>
				{/if}
				{#if renderFailedNames.length > 0}
					<details class="render-failed">
						<summary
							>Kto nie dostanie wiadomości przez brak danych ({renderFailedNames.length})</summary
						>
						<ul>
							{#each renderFailedNames as p (p.id)}
								<li>{p.name}</li>
							{/each}
						</ul>
						<p class="hint">Uzupełnij ich dane w bazie odbiorców albo usuń pole z treści.</p>
					</details>
				{/if}
			</div>
		{:else if !failure}
			<div class="skeletons" aria-hidden="true">
				<span class="skeleton" style:height="2.5rem" style:width="40%"></span>
				<span class="skeleton" style:height="1rem"></span>
				<span class="skeleton" style:height="1rem" style:width="80%"></span>
			</div>
		{/if}

		<!-- What is still missing, so a disabled button explains itself. -->
		<ul class="checklist" aria-label="Przed wysłaniem">
			<li class:done={hasRecipients}>
				<Icon name={hasRecipients ? 'check-circle' : 'users'} />
				{hasRecipients ? 'Odbiorcy wybrani' : 'Wybierz odbiorców'}
			</li>
			<li class:done={body.trim() !== ''}>
				<Icon name={body.trim() !== '' ? 'check-circle' : 'file-text'} />
				{body.trim() !== '' ? 'Treść wpisana' : 'Wpisz treść'}
			</li>
			{#if mayEmail}
				<li class:done={subject.trim() !== ''}>
					<Icon name={subject.trim() !== '' ? 'check-circle' : 'mail'} />
					{subject.trim() !== '' ? 'Temat e-maila wpisany' : 'Wpisz temat e-maila'}
				</li>
			{/if}
		</ul>

		<button
			type="button"
			class="primary next"
			bind:this={nextButton}
			onclick={openConfirmation}
			disabled={!ready}
		>
			Dalej: sprawdź i wyślij <Icon name="arrow-right" />
		</button>
	</aside>
</div>

<dialog
	bind:this={confirmDialog}
	class="confirm-dialog"
	aria-labelledby="confirm-heading"
	oncancel={(e) => {
		e.preventDefault();
		void closeConfirmation();
	}}
>
	{#if confirming && estimate}
		<div class="confirm">
			<h2 id="confirm-heading" tabindex="-1" bind:this={confirmHeading}>Sprawdź i wyślij</h2>
			<p class="confirm-lead">{confirmText(estimate)}</p>

			<dl class="confirm-facts">
				<dt>Kanały</dt>
				<dd>
					<span class="channel-icons inline" aria-hidden="true">
						{#if mayEmail}<Icon name="mail" />{/if}
						{#if maySMS}<Icon name="smartphone" />{/if}
					</span>
					{batchModeText({ channels: targetChannels, respectPreferences })}
				</dd>
				{#if mayEmail && chosenSender}
					<dt>Nadawca e-maila</dt>
					<dd>{addressText(chosenSender)}</dd>
				{/if}
				{#if mayEmail && subject.trim()}
					<dt>Temat</dt>
					<dd>{subject}</dd>
				{/if}
				{#if maySMS}
					<dt>Szacowany koszt SMS</dt>
					<dd><strong>{costText(estimate.costMilli)}</strong></dd>
				{/if}
			</dl>

			{#if estimate.sampleBody}
				<div class="confirm-preview">
					<p class="hint">
						Treść dla: {estimate.sampleRecipientName || 'przykładowy odbiorca'}
					</p>
					<div class="confirm-body">{estimate.sampleBody}</div>
				</div>
			{/if}

			<p class="hint irreversible">
				<Icon name="info" />
				<span>
					{#if respectPreferences}
						Wysyłki nie da się cofnąć. Osoby z preferencją dostaną wiadomość swoim kanałem,
						pozostałe: {channelModeInline[channelMode]}. Treść jest wszędzie ta sama.
					{:else if channelMode === 'email'}
						Wysyłki nie da się cofnąć. Każdy odbiorca dostanie wiadomość tylko e-mailem.
					{:else if channelMode === 'sms'}
						Wysyłki nie da się cofnąć. Każdy odbiorca dostanie wiadomość tylko SMS-em.
					{:else}
						Wysyłki nie da się cofnąć. Każdy odbiorca dostanie tę samą treść e-mailem i SMS-em.
					{/if}
				</span>
			</p>
			{#if sendFailure}
				<p class="error" role="alert">{sendFailure}</p>
			{/if}
			<div class="actions">
				<button type="button" onclick={closeConfirmation} disabled={sending}>
					<Icon name="arrow-left" /> Wróć do edycji
				</button>
				<button type="button" class="primary" onclick={send} disabled={sending} aria-busy={sending}>
					{#if sending}<span class="spinner"></span> Wysyłam…{:else}<Icon name="send" /> Wyślij teraz{/if}
				</button>
			</div>
		</div>
	{/if}
</dialog>

<style>
	.replies .check {
		display: flex;
		align-items: center;
		gap: var(--space-2);
		font-weight: 500;
	}
	.copy-banner {
		display: flex;
		align-items: flex-start;
		gap: var(--space-3);
	}
	.copy-banner p {
		flex: 1;
		margin: 0;
	}
	.copy-banner .dismiss {
		margin: -0.25rem -0.5rem -0.25rem 0;
	}

	.composer {
		display: grid;
		grid-template-columns: minmax(0, 1fr) 20rem;
		gap: var(--space-5);
		align-items: start;
	}
	@media (max-width: 60rem) {
		.composer {
			/* minmax(0, …): a long sender address must not widen the page on phones. */
			grid-template-columns: minmax(0, 1fr);
		}
		.summary {
			position: static;
		}
	}

	.draft,
	.frozen {
		display: flex;
		flex-direction: column;
		gap: var(--space-4);
		min-width: 0;
	}
	.frozen {
		background: none;
		border: 0;
		margin: 0;
		padding: 0;
	}
	.frozen:disabled {
		opacity: 0.7;
	}

	/* Steps */
	.step {
		margin: 0;
		display: flex;
		flex-direction: column;
		gap: var(--space-4);
	}
	.step-head {
		display: flex;
		align-items: center;
		gap: var(--space-3);
	}
	.step-head h2 {
		margin: 0;
		font-size: var(--text-lg);
	}
	.step-no {
		display: grid;
		place-items: center;
		width: 1.75rem;
		height: 1.75rem;
		flex: none;
		border-radius: 50%;
		background: var(--color-surface-muted);
		border: 1px solid var(--color-border);
		color: var(--color-text-muted);
		font-size: var(--text-sm);
		font-weight: 600;
		font-variant-numeric: tabular-nums;
	}
	.head-badge {
		margin-left: auto;
	}
	.field label .hint {
		margin-left: var(--space-1);
	}

	/* Channel choice */
	.channel-mode-group {
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(min(12rem, 100%), 1fr));
		gap: var(--space-2);
	}
	.channel-option {
		position: relative;
		display: flex;
		flex-direction: column;
		gap: var(--space-2);
		padding: var(--space-3) var(--space-4);
		border: 1px solid var(--color-border-strong);
		border-radius: var(--radius-lg);
		background: var(--color-surface);
		cursor: pointer;
		transition:
			border-color var(--dur-fast) var(--ease),
			background-color var(--dur-fast) var(--ease),
			box-shadow var(--dur-fast) var(--ease);
	}
	.channel-option input {
		position: absolute;
		top: var(--space-3);
		right: var(--space-3);
	}
	.channel-option:hover {
		border-color: var(--color-text-faint);
		background: var(--color-surface-hover);
	}
	.channel-option.selected {
		border-color: var(--color-primary);
		background: var(--color-primary-soft);
		box-shadow: inset 0 0 0 1px var(--color-primary);
	}
	.channel-option:has(input:focus-visible) {
		outline: 2px solid var(--color-focus);
		outline-offset: 2px;
	}
	.channel-icons {
		display: inline-flex;
		gap: var(--space-1);
		color: var(--color-text-muted);
	}
	.channel-option.selected .channel-icons {
		color: var(--color-primary);
	}
	.channel-icons.inline {
		margin-right: var(--space-1);
		vertical-align: -0.125em;
	}
	.channel-text {
		display: flex;
		flex-direction: column;
		gap: 0.125rem;
	}
	.channel-text strong {
		font-weight: 500;
	}
	.channel-text span {
		color: var(--color-text-muted);
		font-size: var(--text-sm);
		font-weight: 400;
	}

	/* Who gets which channel */
	.mode-switch {
		margin: 0;
	}
	.mode-hint {
		display: flex;
		flex-direction: column;
		gap: var(--space-2);
	}
	.mode-hint p {
		margin: 0;
	}
	.pref-counts {
		display: flex;
		flex-wrap: wrap;
		gap: var(--space-1) var(--space-4);
		font-size: var(--text-sm);
		color: var(--color-text-muted);
	}
	.pref-counts span {
		display: inline-flex;
		align-items: center;
		gap: var(--space-1);
	}
	.pref-counts strong {
		color: var(--color-text);
		font-variant-numeric: tabular-nums;
	}

	/* Body */
	.body-label {
		display: flex;
		flex-wrap: wrap;
		align-items: flex-end;
		justify-content: space-between;
		gap: var(--space-2);
	}
	.insert {
		display: inline-flex;
		align-items: center;
		gap: var(--space-1);
	}
	.insert .hint {
		margin-right: var(--space-1);
	}
	textarea {
		width: 100%;
		min-height: 10rem;
	}
	.meter {
		display: flex;
		align-items: center;
		gap: var(--space-2);
		min-height: 1.5rem;
		margin: 0;
		color: var(--color-text-muted);
		font-size: var(--text-sm);
		font-variant-numeric: tabular-nums;
	}
	.meter strong {
		color: var(--color-text);
	}
	.spinner.faint {
		color: var(--color-text-faint);
		width: 0.75rem;
		height: 0.75rem;
	}
	.field .hint {
		margin: 0;
	}

	/* Preview: the same words as an e-mail and as an SMS */
	.preview {
		padding: var(--space-4);
		border-radius: var(--radius-lg);
		background: var(--color-surface-sunken);
		border: 1px solid var(--color-border);
	}
	.preview-head {
		display: flex;
		flex-wrap: wrap;
		justify-content: space-between;
		gap: var(--space-2);
		margin-bottom: var(--space-3);
		font-size: var(--text-sm);
		font-weight: 500;
		color: var(--color-text-muted);
	}
	.preview-pair {
		display: grid;
		grid-template-columns: minmax(0, 1fr) 15rem;
		gap: var(--space-4);
		align-items: start;
	}
	.preview.single .preview-pair {
		grid-template-columns: minmax(0, 1fr);
	}
	.preview.single .phone {
		max-width: 17rem;
	}
	.mail {
		background: var(--color-surface);
		border: 1px solid var(--color-border);
		border-radius: var(--radius);
		box-shadow: var(--shadow);
		overflow: hidden;
	}
	.mail-meta {
		display: flex;
		flex-direction: column;
		gap: var(--space-1);
		padding: var(--space-3) var(--space-4);
		border-bottom: 1px solid var(--color-border);
		font-size: var(--text-sm);
	}
	.mail-row {
		display: flex;
		gap: var(--space-3);
		min-width: 0;
	}
	.mail-row .k {
		width: 3.5rem;
		flex: none;
		color: var(--color-text-faint);
	}
	.mail-row .v {
		overflow-wrap: anywhere;
	}
	.empty-subject {
		color: var(--color-text-faint);
	}
	.mail-body {
		padding: var(--space-4);
		white-space: pre-wrap;
		overflow-wrap: anywhere;
		font-size: 0.9375rem;
	}
	.phone {
		padding: var(--space-3) var(--space-3) var(--space-4);
		background: var(--color-surface);
		border: 1px solid var(--color-border-strong);
		border-radius: 24px;
		box-shadow: var(--shadow);
	}
	.phone-top {
		width: 3rem;
		height: 0.25rem;
		margin: 0 auto var(--space-3);
		border-radius: 999px;
		background: var(--color-border-strong);
	}
	.phone-from {
		margin-bottom: var(--space-2);
		text-align: center;
		color: var(--color-text-faint);
		font-size: var(--text-xs);
	}
	.bubble {
		padding: var(--space-2) var(--space-3);
		border-radius: 16px 16px 16px 4px;
		background: var(--color-surface-muted);
		border: 1px solid var(--color-border);
		white-space: pre-wrap;
		overflow-wrap: anywhere;
		font-size: var(--text-sm);
		line-height: 1.45;
	}
	@media (max-width: 40rem) {
		.preview-pair {
			grid-template-columns: minmax(0, 1fr);
		}
		.phone {
			max-width: 17rem;
		}
	}

	/* Groups */
	.groups-head {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		justify-content: space-between;
		gap: var(--space-2) var(--space-4);
	}
	.sub-heading {
		font-size: var(--text-base);
		font-weight: 600;
		margin: 0;
	}
	.mt-section {
		margin-top: var(--space-2);
	}
	.group-search {
		flex: 0 1 16rem;
	}
	.group-search input {
		min-height: 2.25rem;
	}
	.group-kind {
		margin: 0 0 var(--space-2);
		color: var(--color-text-muted);
		font-size: var(--text-sm);
		font-weight: 500;
	}
	.picks {
		list-style: none;
		padding: 0;
		margin: 0;
		display: flex;
		flex-wrap: wrap;
		gap: var(--space-2);
	}
	.pick {
		display: inline-flex;
		align-items: center;
		gap: var(--space-2);
		min-height: 2.25rem;
		padding: 0 var(--space-3);
		border: 1px solid var(--color-border-strong);
		border-radius: var(--radius);
		background: var(--color-surface);
		font-weight: 400;
		font-size: 0.9375rem;
		cursor: pointer;
		user-select: none;
		transition:
			border-color var(--dur-fast) var(--ease),
			background-color var(--dur-fast) var(--ease);
	}
	.pick:hover {
		border-color: var(--color-text-faint);
		background: var(--color-surface-hover);
	}
	.pick:has(input:checked) {
		border-color: var(--color-primary);
		background: var(--color-primary-soft);
	}
	.pick:has(input:focus-visible) {
		outline: 2px solid var(--color-focus);
		outline-offset: 2px;
	}
	.pick input:focus-visible {
		outline: none;
	}
	.pick-count {
		color: var(--color-text-faint);
		font-size: var(--text-sm);
		font-variant-numeric: tabular-nums;
	}
	.pick:has(input:checked) .pick-count {
		color: var(--color-primary);
	}
	.classes {
		display: flex;
		flex-direction: column;
	}
	/* Light dashed lines keep the built-in groups, each class and the custom
	   groups apart, so the many look-alike pills do not run together. */
	.classes,
	.group-section {
		padding-top: var(--space-3);
		border-top: 1px dashed var(--color-border-strong);
	}
	.class-rows {
		list-style: none;
		padding: 0;
		margin: 0;
		display: grid;
		grid-template-columns: repeat(auto-fill, minmax(min(19rem, 100%), 1fr));
		column-gap: var(--space-6);
	}
	.class-rows li {
		display: flex;
		align-items: center;
		gap: var(--space-2);
		padding: var(--space-2) 0;
		border-bottom: 1px dashed var(--color-border);
	}
	.class-name {
		width: 2.75rem;
		flex: none;
		font-weight: 600;
		font-variant-numeric: tabular-nums;
	}

	/* People */
	.chips {
		display: flex;
		flex-wrap: wrap;
		gap: var(--space-2);
		list-style: none;
		padding: 0;
		margin: 0;
	}
	.chip {
		display: inline-flex;
		align-items: center;
		gap: var(--space-2);
		min-height: 2rem;
		padding: 0 var(--space-1) 0 var(--space-3);
		background: var(--color-surface-muted);
		border: 1px solid var(--color-border);
		border-radius: 999px;
		font-size: var(--text-sm);
	}
	.chip.excluded {
		background: var(--color-danger-soft);
		border-color: var(--color-danger-border);
	}
	.chip.excluded .chip-name,
	.chip-excluded .chip-name {
		text-decoration: line-through;
		color: var(--color-text-muted);
	}
	.chip small {
		color: var(--color-danger);
	}
	.chip-remove {
		display: grid;
		place-items: center;
		min-height: 0;
		width: 1.5rem;
		height: 1.5rem;
		padding: 0;
		border: 0;
		border-radius: 50%;
		background: none;
		color: var(--color-text-muted);
	}
	.chip-remove:hover:not(:disabled) {
		background: var(--color-surface-hover);
		color: var(--color-text);
	}
	.person-picker > summary {
		min-height: 2.25rem;
	}

	/* People with missing data */
	.incomplete-section {
		padding: var(--space-4);
		background: var(--color-warning-soft);
		border: 1px solid var(--color-warning-border);
		border-radius: var(--radius-lg);
	}
	.incomplete-heading {
		display: flex;
		align-items: center;
		gap: var(--space-2);
		margin: 0 0 var(--space-2);
		color: var(--color-warning);
		font-size: var(--text-base);
	}
	.incomplete-section > .hint {
		margin-bottom: var(--space-3);
	}
	.incomplete-list {
		list-style: none;
		padding: 0;
		margin: 0;
		display: flex;
		flex-direction: column;
		gap: var(--space-2);
	}
	.incomplete-list li {
		display: flex;
		flex-direction: column;
		gap: var(--space-3);
		padding: var(--space-3);
		background: var(--color-surface);
		border: 1px solid var(--color-border);
		border-radius: var(--radius);
	}
	.inc-row {
		display: flex;
		flex-wrap: wrap;
		justify-content: space-between;
		align-items: center;
		gap: var(--space-2);
	}
	.inc-details {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: var(--space-2);
	}
	.inc-details strong {
		font-weight: 500;
	}
	.inc-actions {
		display: flex;
		gap: var(--space-1);
	}
	.fix-form {
		display: flex;
		flex-direction: column;
		gap: var(--space-3);
		padding: var(--space-3);
		background: var(--color-surface-muted);
		border-radius: var(--radius-sm);
	}
	.fix-heading {
		font-size: var(--text-sm);
	}
	.fix-form .error {
		margin: 0;
	}
	.fix-inputs {
		display: flex;
		flex-wrap: wrap;
		gap: var(--space-3);
	}
	.fix-inputs .field {
		flex: 1 1 12rem;
		font-size: var(--text-sm);
		color: var(--color-text-muted);
	}
	.fix-buttons {
		display: flex;
		gap: var(--space-2);
	}
	.excluded-section {
		display: flex;
		flex-direction: column;
		gap: var(--space-2);
	}
	.excluded-section .sub-heading {
		font-size: var(--text-sm);
		color: var(--color-text-muted);
	}

	/* Summary */
	.summary {
		position: sticky;
		/* Below the sticky site header. */
		top: calc(var(--header-height) + var(--space-4));
		display: flex;
		flex-direction: column;
		gap: var(--space-4);
		padding: var(--space-5);
		border: 1px solid var(--color-border);
		border-radius: var(--radius-lg);
		background: var(--color-surface);
		box-shadow: var(--shadow-sm);
	}
	.summary-head {
		display: flex;
		align-items: center;
		justify-content: space-between;
	}
	.summary h2 {
		margin: 0;
		font-size: var(--text-lg);
	}
	.summary .error,
	.summary .hint {
		margin: 0;
	}
	.summary[aria-busy='true'] dl,
	.summary[aria-busy='true'] .total {
		opacity: 0.6;
	}
	.total {
		display: flex;
		align-items: baseline;
		gap: var(--space-2);
		margin-bottom: var(--space-3);
		transition: opacity var(--dur) var(--ease);
	}
	.total-n {
		font-size: var(--text-3xl);
		font-weight: 600;
		line-height: 1;
		letter-spacing: -0.02em;
		font-variant-numeric: tabular-nums;
	}
	.total.none .total-n {
		color: var(--color-text-faint);
	}
	.total-label {
		color: var(--color-text-muted);
	}
	dl {
		display: grid;
		grid-template-columns: 1fr auto;
		/* No column gap, so the line above the cost runs unbroken. */
		gap: var(--space-2) 0;
		margin: 0;
		font-size: var(--text-sm);
		transition: opacity var(--dur) var(--ease);
	}
	dt {
		display: flex;
		align-items: center;
		gap: var(--space-2);
		padding-right: var(--space-3);
		color: var(--color-text-muted);
	}
	dd {
		margin: 0;
		text-align: right;
		font-variant-numeric: tabular-nums;
	}
	.cost {
		border-top: 1px solid var(--color-border);
		padding-top: var(--space-2);
		margin-top: var(--space-1);
		color: var(--color-text);
		font-size: var(--text-base);
		font-weight: 600;
	}
	.pending-row {
		grid-column: 1 / -1;
	}
	.warnings {
		list-style: none;
		padding: 0;
		margin: var(--space-3) 0 0;
		display: flex;
		flex-direction: column;
		gap: var(--space-2);
		color: var(--color-warning);
		font-size: var(--text-sm);
	}
	.warnings li {
		display: flex;
		gap: var(--space-2);
	}
	.warnings :global(svg) {
		margin-top: 0.1875rem;
	}
	.render-failed {
		margin-top: var(--space-3);
		font-size: var(--text-sm);
	}
	.render-failed ul {
		margin: var(--space-2) 0;
		padding-left: var(--space-5);
	}
	.skeletons {
		display: flex;
		flex-direction: column;
		gap: var(--space-3);
		min-height: 6rem;
	}
	.checklist {
		list-style: none;
		padding: var(--space-3) 0 0;
		margin: 0;
		border-top: 1px solid var(--color-border);
		display: flex;
		flex-direction: column;
		gap: var(--space-2);
		font-size: var(--text-sm);
		color: var(--color-text-muted);
	}
	.checklist li {
		display: flex;
		align-items: center;
		gap: var(--space-2);
	}
	.checklist li.done {
		color: var(--color-text);
	}
	.checklist li.done :global(svg) {
		color: var(--color-success);
	}
	.next {
		width: 100%;
		min-height: 2.75rem;
	}

	/* Final confirmation dialog */
	.confirm-dialog {
		padding: 0;
		border: 1px solid var(--color-border);
		border-radius: var(--radius-xl);
		background: var(--color-surface);
		color: var(--color-text);
		box-shadow: var(--shadow-lg);
		width: min(34rem, calc(100vw - 2rem));
		max-height: calc(100dvh - 2rem);
		overflow: auto;
	}
	.confirm-dialog[open] {
		animation: dialog-in var(--dur-slow) var(--ease);
	}
	.confirm-dialog::backdrop {
		background: var(--color-backdrop);
	}
	.confirm {
		display: flex;
		flex-direction: column;
		gap: var(--space-4);
		padding: var(--space-5);
	}
	.confirm h2 {
		margin: 0;
		font-size: var(--text-xl);
		outline: none;
	}
	.confirm-lead {
		margin: calc(-1 * var(--space-2)) 0 0;
		font-size: var(--text-lg);
	}
	.confirm-facts {
		grid-template-columns: max-content 1fr;
		gap: var(--space-2) var(--space-4);
		padding: var(--space-3) var(--space-4);
		border: 1px solid var(--color-border);
		border-radius: var(--radius);
		background: var(--color-surface-muted);
	}
	.confirm-facts dd {
		text-align: left;
		overflow-wrap: anywhere;
	}
	.confirm-preview .hint {
		margin: 0 0 var(--space-2);
	}
	.confirm-body {
		max-height: 12rem;
		overflow: auto;
		padding: var(--space-3) var(--space-4);
		border: 1px solid var(--color-border);
		border-left: 3px solid var(--color-primary);
		border-radius: var(--radius-sm);
		white-space: pre-wrap;
		overflow-wrap: anywhere;
		font-size: 0.9375rem;
	}
	.irreversible {
		display: flex;
		gap: var(--space-2);
		margin: 0;
	}
	.irreversible :global(svg) {
		margin-top: 0.1875rem;
	}
	.confirm .error {
		margin: 0;
	}
	.actions {
		display: flex;
		flex-wrap: wrap;
		justify-content: flex-end;
		gap: var(--space-2);
	}
	@media (max-width: 30rem) {
		.actions {
			flex-direction: column-reverse;
		}
		.actions button {
			width: 100%;
		}
	}
	@keyframes dialog-in {
		from {
			opacity: 0;
			transform: translateY(8px) scale(0.98);
		}
	}
</style>
