// Confirmation dialogs and toasts shared by every page. Both live in the root
// layout (ConfirmDialog.svelte, Toaster.svelte); pages only call askConfirm()
// and toast(). The state is only ever changed from event handlers in the
// browser, never during server rendering, so it is not shared between requests.
import { untrack } from 'svelte';

export type ConfirmOptions = {
	title: string;
	/** One or two sentences: what happens and what it does not undo. */
	message?: string;
	confirmLabel?: string;
	cancelLabel?: string;
	/** "danger" for deleting, blocking and other actions that cannot be undone. */
	tone?: 'default' | 'danger';
	/**
	 * A phrase to type before the confirm button works, for the most serious
	 * steps (e.g. switching on real sending). Compared ignoring case and spaces
	 * around it.
	 */
	requireText?: string;
};

/** Whether `typed` matches the phrase a dialog asks for. */
export function phraseMatches(typed: string, phrase: string): boolean {
	return typed.trim().toLocaleUpperCase('pl') === phrase.trim().toLocaleUpperCase('pl');
}

type PendingConfirm = { options: ConfirmOptions; resolve: (ok: boolean) => void };

export class ConfirmQueue {
	current = $state<PendingConfirm | null>(null);

	/** Opens the dialog; resolves true when confirmed, false when cancelled. */
	ask(options: ConfirmOptions): Promise<boolean> {
		return new Promise((resolve) => {
			// A second question replaces the first, which counts as cancelled. Read
			// untracked: asking from inside an $effect must not make that effect
			// depend on the queue and re-run (and re-ask) on every write.
			untrack(() => this.current)?.resolve(false);
			this.current = { options, resolve };
		});
	}

	settle(ok: boolean) {
		const pending = this.current;
		this.current = null;
		pending?.resolve(ok);
	}
}

export const confirmer = new ConfirmQueue();

export function askConfirm(options: ConfirmOptions): Promise<boolean> {
	return confirmer.ask(options);
}

export type ToastTone = 'success' | 'error' | 'info';
/** A button in a toast, e.g. "Cofnij". Pressing it also closes the toast. */
export type ToastAction = { label: string; run: () => void };
export type Toast = { id: number; text: string; tone: ToastTone; action?: ToastAction };

/** How long a toast stays; errors stay longer, they are worth reading twice. */
export const toastDuration: Record<ToastTone, number> = {
	success: 4500,
	info: 5000,
	error: 8000
};

/** A toast with a button stays longer: there is something to decide. */
export const actionToastDuration = 10_000;

export class ToastQueue {
	items = $state<Toast[]>([]);
	#next = 1;
	#timers = new Map<number, ReturnType<typeof setTimeout>>();

	show(text: string, tone: ToastTone = 'success', action?: ToastAction): number {
		const id = this.#next++;
		// Pages call toast() from $effect; reading the list untracked keeps such an
		// effect from depending on the list it changes (an endless update loop).
		const current = untrack(() => this.items);
		// The same message twice in a row replaces the older one instead of stacking.
		this.items = [...current.filter((t) => t.text !== text), { id, text, tone, action }].slice(-4);
		this.#timers.set(
			id,
			setTimeout(() => this.dismiss(id), action ? actionToastDuration : toastDuration[tone])
		);
		return id;
	}

	dismiss(id: number) {
		clearTimeout(this.#timers.get(id));
		this.#timers.delete(id);
		this.items = untrack(() => this.items).filter((t) => t.id !== id);
	}
}

export const toasts = new ToastQueue();

/** Shows a short message in the corner without moving anything on the page. */
export function toast(text: string, tone: ToastTone = 'success', action?: ToastAction): number {
	return toasts.show(text, tone, action);
}
