<script lang="ts">
	import Icon from '$lib/components/Icon.svelte';
	import { plural } from '$lib/format/text';
	import { recipientTypeLabel } from '$lib/format/recipients';
	import type { PageProps } from './$types';

	let { data }: PageProps = $props();
</script>

<svelte:head>
	<title>Możliwe duplikaty — Odbiorcy — DoYouSend</title>
</svelte:head>

<a class="back" href="/odbiorcy"><Icon name="arrow-left" /> Odbiorcy</a>
<div class="page-head">
	<div>
		<h1>Możliwe duplikaty</h1>
		<p class="lead">
			Osoby tego samego typu o tym samym imieniu i nazwisku. Zwykle to ta sama osoba dodana drugi
			raz z innym e-mailem albo telefonem — wtedy popraw dane w jednym wpisie i usuń drugi. Dwie
			różne osoby mogą jednak nosić to samo imię i nazwisko, więc sprawdź klasę i kontakt przed
			usunięciem.
		</p>
	</div>
</div>

{#if data.failure}
	<div class="error" role="alert"><p>{data.failure}</p></div>
{:else if data.groups.length === 0}
	<div class="empty" role="status">
		<Icon name="check-circle" size={24} />
		<p>Nie znaleziono możliwych duplikatów</p>
	</div>
{:else}
	<p class="count">
		{data.groups.length}
		{plural(data.groups.length, 'grupa', 'grupy', 'grup')} do sprawdzenia
	</p>
	{#each data.groups as group (group.recipients.map((r) => r.id).join())}
		<section class="group" aria-label={group.name}>
			<h2>
				<Icon name="copy" />
				{group.name}
				<span class="badge">{recipientTypeLabel(group.recipients[0]?.type ?? 'parent')}</span>
			</h2>
			<table>
				<thead>
					<tr>
						<th>Klasa</th>
						<th>E-mail</th>
						<th>Telefon</th>
						<th><span class="visually-hidden">Akcje</span></th>
					</tr>
				</thead>
				<tbody>
					{#each group.recipients as r (r.id)}
						<tr>
							<td>
								{#if r.classes.length > 0}{r.classes.join(', ')}{:else}<span class="muted">—</span
									>{/if}
							</td>
							<td class="contact">
								{#if r.email}{r.email}{:else}<span class="muted">—</span>{/if}
							</td>
							<td class="contact">
								{#if r.phone}{r.phone}{:else}<span class="muted">—</span>{/if}
							</td>
							<td class="action">
								<a
									class="button small"
									href="/odbiorcy/{r.id}"
									aria-label="Otwórz wpis: {r.firstName} {r.lastName}">Otwórz</a
								>
							</td>
						</tr>
					{/each}
				</tbody>
			</table>
		</section>
	{/each}
{/if}

<style>
	.count {
		color: var(--color-text-muted);
		font-size: var(--text-sm);
	}
	.group {
		margin: var(--space-5) 0;
	}
	.group h2 {
		display: flex;
		align-items: center;
		gap: var(--space-2);
		font-size: var(--text-base);
		margin: 0 0 var(--space-2);
	}
	.group h2 > :global(svg) {
		color: var(--color-text-faint);
	}
	.contact {
		overflow-wrap: anywhere;
	}
	.action {
		text-align: right;
		vertical-align: middle;
		width: 1%;
	}
</style>
