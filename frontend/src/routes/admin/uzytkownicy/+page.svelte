<script lang="ts">
	import { enhance } from '$app/forms';
	import type { SubmitFunction } from '@sveltejs/kit';
	import { roleLabels } from '$lib/access';
	import Icon from '$lib/components/Icon.svelte';
	import { askConfirm, toast, type ConfirmOptions } from '$lib/components/feedback.svelte';
	import type { PageProps } from './$types';
	import { dateTimeText } from '../format';
	import { senderStatusLabels, type NewUserValues } from './users';

	let { data, form }: PageProps = $props();

	const createForm = $derived(form?.action === 'create' ? form : null);
	const createValues: NewUserValues = $derived(
		(createForm && 'values' in createForm ? createForm.values : undefined) ?? {
			email: '',
			fullName: '',
			role: 'sender'
		}
	);
	const createFields: Record<string, string> = $derived(
		(createForm && 'fields' in createForm ? createForm.fields : undefined) ?? {}
	);
	const senderOf = (id: string) => data.senders?.items.find((s) => s.userId === id);
	const rowMessage = (id: string) =>
		form && form.action !== 'create' && 'id' in form && form.id === id ? form : null;

	// The form being sent, as "<action>:<user id>"; its button shows progress
	// and every button of that row waits, so nothing is sent twice.
	let pending = $state<string | null>(null);

	/** enhance with a progress state and, for destructive actions, a confirmation. */
	function guarded(key: string, question?: ConfirmOptions): SubmitFunction {
		return async ({ cancel }) => {
			if (question && !(await askConfirm(question))) {
				cancel();
				return;
			}
			pending = key;
			return async ({ update }) => {
				await update();
				pending = null;
			};
		};
	}
	const busy = (id: string) => pending !== null && pending.endsWith(`:${id}`);

	// Successes are confirmed in the corner, so the table does not shift; failures stay
	// inline in the row they belong to.
	$effect(() => {
		if (form && 'done' in form && typeof form.done === 'string') toast(form.done);
	});

	const initials = (name: string) =>
		name
			.split(/\s+/)
			.filter(Boolean)
			.slice(0, 2)
			.map((w) => w[0]?.toUpperCase() ?? '')
			.join('');
</script>

<svelte:head>
	<title>Użytkownicy — DoYouSend</title>
</svelte:head>

<a class="back" href="/admin"><Icon name="arrow-left" /> Panel administratora</a>
<div class="page-head">
	<div>
		<h1>Użytkownicy</h1>
		<p class="lead">
			<strong>Administrator</strong> zarządza odbiorcami, grupami, kontami i konfiguracją.
			<strong>Wysyłający</strong> (dyrektor lub upoważniony pracownik) tworzy i wysyła komunikaty.
			Kolumna „Nadawca e-mail” to weryfikacja pojedynczego adresu w SendGrid; domeny szkoły i adresy
			wspólne ustawisz w <a href="/admin/nadawcy">Nadawcach e-maili</a>.
		</p>
	</div>
	<div class="actions">
		<a class="button primary" href="#new-user"><Icon name="user-plus" /> Nowe konto</a>
	</div>
</div>

{#if data.senders && !data.senders.live}
	<p class="alert">
		Nadawcy e-mail działają w trybie testowym (DRY_RUN lub operator inny niż SendGrid): zgłoszenie
		niczego nie wysyła, a pierwsze sprawdzenie od razu pokazuje adres jako potwierdzony.
	</p>
{/if}

{#if data.loadFailed}
	<p class="error" role="alert">Nie udało się wczytać listy kont. Odśwież stronę.</p>
{:else}
	<div class="table-scroll">
		<table>
			<thead>
				<tr>
					<th scope="col">Imię i nazwisko</th>
					<th scope="col">E-mail</th>
					<th scope="col">Rola</th>
					<th scope="col">Stan</th>
					<th scope="col">Ostatnie logowanie</th>
					<th scope="col">Nadawca e-mail</th>
					<th scope="col">Akcje</th>
				</tr>
			</thead>
			<tbody>
				{#each data.users as user (user.id)}
					{@const message = rowMessage(user.id)}
					{@const isSelf = user.id === data.user?.id}
					<tr class:disabled={user.disabled}>
						<td>
							<span class="person">
								<span class="avatar" aria-hidden="true">{initials(user.fullName)}</span>
								<span>
									{user.fullName}
									{#if isSelf}<small class="muted">(Ty)</small>{/if}
								</span>
							</span>
						</td>
						<td class="email">{user.email}</td>
						<td>
							<form
								method="POST"
								action="?/update"
								use:enhance={guarded(`role:${user.id}`)}
								class="inline"
							>
								<input type="hidden" name="id" value={user.id} />
								<select name="role" aria-label="Rola: {user.fullName}" disabled={isSelf}>
									<option value="sender" selected={user.role === 'sender'}
										>{roleLabels.sender}</option
									>
									<option value="admin" selected={user.role === 'admin'}>{roleLabels.admin}</option>
								</select>
								{#if !isSelf}
									<button type="submit" class="small" disabled={busy(user.id)}>
										{pending === `role:${user.id}` ? 'Zapisuję…' : 'Zmień'}
									</button>
								{/if}
							</form>
						</td>
						<td>
							{#if user.disabled}
								<span class="badge danger"><span class="dot"></span>zablokowane</span>
							{:else}
								<span class="badge success"><span class="dot"></span>aktywne</span>
							{/if}
						</td>
						<td class="when" data-label="Ostatnie logowanie">{dateTimeText(user.lastLoginAt)}</td>
						<td>
							{#if data.senders === null}
								<span class="muted">niedostępne</span>
							{:else}
								{@const sender = senderOf(user.id)}
								<div class="actions">
									{#if sender}
										<span
											class="badge"
											class:success={sender.status === 'verified'}
											class:danger={sender.status === 'missing'}
											class:warning={sender.status === 'pending'}
											><span class="dot"></span>{senderStatusLabels[sender.status]}</span
										>
										<div class="inline">
											{#if sender.status !== 'verified'}
												<form
													method="POST"
													action="?/senderCheck"
													use:enhance={guarded(`senderCheck:${user.id}`)}
													class="inline"
												>
													<input type="hidden" name="id" value={user.id} />
													<button type="submit" class="small" disabled={busy(user.id)}>
														<Icon name="refresh" />
														{pending === `senderCheck:${user.id}` ? 'Sprawdzam…' : 'Sprawdź'}
													</button>
												</form>
											{/if}
											{#if sender.status === 'pending'}
												<form
													method="POST"
													action="?/senderResend"
													use:enhance={guarded(`senderResend:${user.id}`)}
													class="inline"
												>
													<input type="hidden" name="id" value={user.id} />
													<button type="submit" class="small" disabled={busy(user.id)}
														><Icon name="send" /> Wyślij link ponownie</button
													>
												</form>
											{/if}
											<form
												method="POST"
												action="?/senderRemove"
												use:enhance={guarded(`senderRemove:${user.id}`, {
													title: `Usunąć nadawcę ${sender.fromEmail}?`,
													message:
														'Żeby znów wysyłać z tego adresu, trzeba go będzie zgłosić i potwierdzić od nowa.',
													confirmLabel: 'Usuń nadawcę',
													tone: 'danger'
												})}
												class="inline"
											>
												<input type="hidden" name="id" value={user.id} />
												<button
													type="submit"
													class="ghost small icon-only remove"
													disabled={busy(user.id)}
													title="Usuń nadawcę"
													aria-label="Usuń nadawcę {sender.fromEmail}"><Icon name="trash" /></button
												>
											</form>
										</div>
									{:else if !user.disabled}
										<form
											method="POST"
											action="?/senderRequest"
											use:enhance={guarded(`senderRequest:${user.id}`)}
											class="inline"
										>
											<input type="hidden" name="id" value={user.id} />
											<button
												type="submit"
												class="small"
												disabled={busy(user.id)}
												title="SendGrid wyśle link potwierdzający na {user.email}"
											>
												{pending === `senderRequest:${user.id}`
													? 'Zgłaszam…'
													: 'Zgłoś do weryfikacji'}
											</button>
										</form>
									{:else}
										<span class="muted">—</span>
									{/if}
								</div>
							{/if}
						</td>
						<td>
							<div class="actions">
								{#if !isSelf}
									<form
										method="POST"
										action="?/update"
										use:enhance={guarded(
											`block:${user.id}`,
											user.disabled
												? undefined
												: {
														title: `Zablokować konto ${user.fullName}?`,
														message:
															'Ta osoba zostanie wylogowana i nie zaloguje się, dopóki jej nie odblokujesz.',
														confirmLabel: 'Zablokuj konto',
														tone: 'danger'
													}
										)}
										class="inline"
									>
										<input type="hidden" name="id" value={user.id} />
										<input type="hidden" name="disabled" value={user.disabled ? 'false' : 'true'} />
										<button
											type="submit"
											class="small"
											class:danger={!user.disabled}
											disabled={busy(user.id)}
										>
											<Icon name={user.disabled ? 'refresh' : 'lock'} />
											{user.disabled ? 'Odblokuj' : 'Zablokuj'}
										</button>
									</form>
								{/if}
								<details>
									<summary><Icon name="pencil" /> Imię i nazwisko</summary>
									<form
										method="POST"
										action="?/update"
										use:enhance={guarded(`rename:${user.id}`)}
										class="password"
									>
										<input type="hidden" name="id" value={user.id} />
										<label>
											Imię i nazwisko
											<input name="fullName" value={user.fullName} autocomplete="off" required />
										</label>
										<button type="submit" class="small primary" disabled={busy(user.id)}>
											{pending === `rename:${user.id}` ? 'Zapisuję…' : 'Zapisz'}
										</button>
									</form>
								</details>
								<details>
									<summary><Icon name="key" /> Nowe hasło</summary>
									<form
										method="POST"
										action="?/password"
										use:enhance={guarded(`password:${user.id}`)}
										class="password"
									>
										<input type="hidden" name="id" value={user.id} />
										<label>
											Nowe hasło (min. 12 znaków)
											<input
												name="password"
												type="password"
												autocomplete="new-password"
												minlength="12"
												required
											/>
										</label>
										<button type="submit" class="small primary" disabled={busy(user.id)}>
											{pending === `password:${user.id}` ? 'Zapisuję…' : 'Ustaw hasło'}
										</button>
									</form>
								</details>
								{#if message?.failure}
									<p class="error" role="alert">{message.failure}</p>
								{/if}
							</div>
						</td>
					</tr>
				{/each}
			</tbody>
		</table>
	</div>
{/if}

<section class="card new-user" aria-labelledby="new-user">
	<h2 id="new-user"><Icon name="user-plus" size={18} /> Nowe konto</h2>
	<form
		method="POST"
		action="?/create"
		use:enhance={guarded('create:new')}
		class="create"
		novalidate
	>
		{#if createForm && 'failure' in createForm && createForm.failure}
			<p class="error" role="alert">{createForm.failure}</p>
		{/if}
		<label>
			Imię i nazwisko
			<input
				name="fullName"
				value={createValues.fullName}
				autocomplete="off"
				aria-invalid={createFields.fullName ? 'true' : undefined}
				aria-describedby={createFields.fullName ? 'new-fullName-error' : undefined}
			/>
			{#if createFields.fullName}<span class="field-error" id="new-fullName-error"
					>{createFields.fullName}</span
				>{/if}
		</label>
		<label>
			E-mail (login)
			<input
				name="email"
				type="email"
				value={createValues.email}
				autocomplete="off"
				aria-invalid={createFields.email ? 'true' : undefined}
				aria-describedby={createFields.email ? 'new-email-error' : undefined}
			/>
			{#if createFields.email}<span class="field-error" id="new-email-error"
					>{createFields.email}</span
				>{/if}
		</label>
		<label>
			Rola
			<select name="role">
				<option value="sender" selected={createValues.role !== 'admin'}>{roleLabels.sender}</option>
				<option value="admin" selected={createValues.role === 'admin'}>{roleLabels.admin}</option>
			</select>
		</label>
		<label>
			Hasło startowe (min. 12 znaków)
			<input
				name="password"
				type="password"
				autocomplete="new-password"
				aria-invalid={createFields.password ? 'true' : undefined}
				aria-describedby={createFields.password ? 'new-password-error' : 'new-password-hint'}
			/>
			{#if createFields.password}<span class="field-error" id="new-password-error"
					>{createFields.password}</span
				>{/if}
		</label>
		<p class="hint" id="new-password-hint">
			Przekaż hasło osobiście, nie e-mailem. Po zalogowaniu użytkownik zmieni je sam w „Moim
			koncie”.
		</p>
		<button type="submit" class="primary" disabled={pending === 'create:new'}>
			<Icon name="plus" />
			{pending === 'create:new' ? 'Tworzę…' : 'Utwórz konto'}
		</button>
	</form>
</section>

<style>
	.table-scroll {
		overflow-x: auto;
	}
	tr.disabled td {
		color: var(--color-text-muted);
	}
	.person {
		display: inline-flex;
		align-items: center;
		gap: var(--space-2);
		font-weight: 500;
	}
	.avatar {
		display: grid;
		place-items: center;
		width: 1.75rem;
		height: 1.75rem;
		flex: none;
		border-radius: 50%;
		background: var(--color-surface-sunken);
		border: 1px solid var(--color-border);
		color: var(--color-text-muted);
		font-size: var(--text-xs);
		font-weight: 600;
	}
	/* Break long addresses only at the edge, never inside a short one. */
	.email {
		overflow-wrap: break-word;
	}
	.when {
		white-space: nowrap;
		color: var(--color-text-muted);
	}
	.inline {
		display: inline-flex;
		flex-wrap: wrap;
		gap: var(--space-1);
		align-items: center;
	}
	.inline select {
		min-height: 2rem;
		padding-top: var(--space-1);
		padding-bottom: var(--space-1);
		font-size: var(--text-sm);
	}
	td .actions {
		display: flex;
		flex-direction: column;
		align-items: flex-start;
		gap: var(--space-2);
		min-width: 12rem;
	}
	.remove:hover:not(:disabled) {
		color: var(--color-danger);
	}
	/* The rename and password forms open from summaries that look like small buttons. */
	details > summary {
		min-height: 2rem;
		padding: 0 var(--space-2);
		font-size: var(--text-sm);
		color: var(--color-text-muted);
	}
	details > summary::before {
		display: none;
	}
	details > summary:hover {
		background: var(--color-surface-hover);
		color: var(--color-text);
	}
	details[open] > summary {
		color: var(--color-text);
	}
	.password,
	.create {
		display: flex;
		flex-direction: column;
		gap: var(--space-3);
		max-width: 26rem;
	}
	.password {
		margin: var(--space-2) 0;
		padding: var(--space-3);
		border: 1px solid var(--color-border);
		border-radius: var(--radius);
		background: var(--color-surface-muted);
	}
	label {
		display: flex;
		flex-direction: column;
		gap: var(--space-1);
	}
	.password label {
		font-size: var(--text-sm);
	}
	.create button,
	.password button {
		align-self: flex-start;
	}
	.new-user {
		max-width: 36rem;
		margin-top: var(--space-6);
		scroll-margin-top: calc(var(--header-height) + var(--space-4));
	}
	.new-user h2 {
		display: flex;
		align-items: center;
		gap: var(--space-2);
		font-size: var(--text-lg);
	}
	.new-user h2 :global(svg) {
		color: var(--color-text-muted);
	}
	@media (max-width: 48rem) {
		table,
		thead,
		tbody,
		tr,
		th,
		td {
			display: block;
		}
		thead {
			display: none;
		}
		tr {
			border-bottom: 1px solid var(--color-border);
			padding: var(--space-3) var(--space-4);
		}
		td {
			border: none;
			padding: var(--space-1) 0;
		}
		/* A card has no row to highlight; the cell backgrounds would show as patches. */
		tbody tr:hover > * {
			background: none;
		}
		/* The only bare value in a card: say what the date is. */
		td.when::before {
			content: attr(data-label) ': ';
		}
	}
</style>
