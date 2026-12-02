<script lang="ts">
	import { onMount } from 'svelte';
	import { nextTheme, parseTheme, themeLabels, themeStorageKey, type Theme } from '$lib/theme';
	import Icon from './Icon.svelte';

	const icons = { system: 'monitor', light: 'sun', dark: 'moon' } as const;

	let theme = $state<Theme>('system');

	onMount(() => {
		try {
			theme = parseTheme(localStorage.getItem(themeStorageKey));
		} catch {
			// Storage blocked: stay on the system theme.
		}
	});

	function cycle() {
		theme = nextTheme(theme);
		const root = document.documentElement;
		if (theme === 'system') {
			delete root.dataset.theme;
		} else {
			root.dataset.theme = theme;
		}
		try {
			if (theme === 'system') {
				localStorage.removeItem(themeStorageKey);
			} else {
				localStorage.setItem(themeStorageKey, theme);
			}
		} catch {
			// The choice still applies for this page view.
		}
	}
</script>

<button type="button" class="ghost icon-only" onclick={cycle} title={themeLabels[theme]}>
	<Icon name={icons[theme]} size={18} />
	<span class="visually-hidden">{themeLabels[theme]}. Kliknij, aby zmienić.</span>
</button>
