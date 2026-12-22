// Keyboard shortcuts of the inbox. A single key is only a shortcut when nobody
// is typing and no modifier is held, so browser and screen-reader commands work.

export type InboxCommand =
	'down' | 'up' | 'archive' | 'reply' | 'unread' | 'undo' | 'search' | 'compose' | 'help' | 'back';

export const shortcutHelp: { keys: string[]; text: string }[] = [
	{ keys: ['j'], text: 'następna rozmowa' },
	{ keys: ['k'], text: 'poprzednia rozmowa' },
	{ keys: ['Enter'], text: 'otwórz zaznaczoną' },
	{ keys: ['r'], text: 'odpowiedz' },
	{ keys: ['e'], text: 'do archiwum' },
	{ keys: ['Shift', 'u'], text: 'oznacz jako nieprzeczytaną' },
	{ keys: ['z'], text: 'cofnij ostatnią zmianę' },
	{ keys: ['u'], text: 'wróć do listy' },
	{ keys: ['/'], text: 'szukaj' },
	{ keys: ['c'], text: 'nowa wiadomość' },
	{ keys: ['Ctrl', 'Enter'], text: 'wyślij odpowiedź' },
	{ keys: ['Esc'], text: 'wyjdź z pola' },
	{ keys: ['?'], text: 'ta ściąga' }
];

type Key = Pick<KeyboardEvent, 'key' | 'ctrlKey' | 'metaKey' | 'altKey' | 'shiftKey'>;

/** The command of a key press, or null when it is not a shortcut. */
export function commandFor(e: Key): InboxCommand | null {
	if (e.ctrlKey || e.metaKey || e.altKey) return null;
	// "?" and "/" need Shift on some layouts, so Shift is not checked for them.
	if (e.key === '?') return 'help';
	if (e.key === '/') return 'search';
	const key = e.key.toLowerCase();
	if (e.shiftKey) return key === 'u' ? 'unread' : null;
	switch (key) {
		case 'j':
			return 'down';
		case 'k':
			return 'up';
		case 'e':
			return 'archive';
		case 'r':
			return 'reply';
		case 'u':
			return 'back';
		case 'z':
			return 'undo';
		case 'c':
			return 'compose';
		default:
			return null;
	}
}

/** Whether the key press belongs to a field. */
export function isTyping(target: EventTarget | null): boolean {
	return (
		target instanceof HTMLElement &&
		(target.isContentEditable || target.closest('input, textarea, select') !== null)
	);
}

const storageKey = 'dys-inbox-shortcuts';

/** On unless switched off in this browser. */
export function shortcutsEnabled(): boolean {
	try {
		return localStorage.getItem(storageKey) !== 'off';
	} catch {
		return true;
	}
}

export function setShortcutsEnabled(on: boolean): void {
	try {
		if (on) localStorage.removeItem(storageKey);
		else localStorage.setItem(storageKey, 'off');
	} catch {
		// Storage blocked: the choice lasts until the page is reloaded.
	}
}
