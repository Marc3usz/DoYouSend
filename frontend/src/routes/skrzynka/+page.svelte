<script lang="ts">
	import Icon from '$lib/components/Icon.svelte';
</script>

<svelte:head>
	<title>Skrzynka — DoYouSend</title>
</svelte:head>

<div class="empty">
	<Icon name="inbox" size={24} />
	<p>Wybierz rozmowę z listy.</p>
	<p>
		Są tu odpowiedzi na Twoje wiadomości, e-mailem i SMS-em, w jednym wątku na osobę. Odpowiadasz
		stąd, a wiadomość idzie tym kanałem, którym ktoś napisał.
	</p>
</div>
