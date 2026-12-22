import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import {
	actionToastDuration,
	ConfirmQueue,
	phraseMatches,
	ToastQueue,
	toastDuration
} from './feedback.svelte';

describe('ConfirmQueue', () => {
	it('resolves with the answer', async () => {
		const q = new ConfirmQueue();
		const answer = q.ask({ title: 'Usunąć?' });
		expect(q.current?.options.title).toBe('Usunąć?');
		q.settle(true);
		await expect(answer).resolves.toBe(true);
		expect(q.current).toBeNull();
	});

	it('cancels an open question when another one is asked', async () => {
		const q = new ConfirmQueue();
		const first = q.ask({ title: 'Pierwsze' });
		const second = q.ask({ title: 'Drugie' });
		await expect(first).resolves.toBe(false);
		expect(q.current?.options.title).toBe('Drugie');
		q.settle(false);
		await expect(second).resolves.toBe(false);
	});

	it('ignores a settle without an open question', () => {
		const q = new ConfirmQueue();
		expect(() => q.settle(true)).not.toThrow();
	});
});

describe('ToastQueue', () => {
	beforeEach(() => vi.useFakeTimers());
	afterEach(() => vi.useRealTimers());

	it('dismisses a toast after its duration', () => {
		const q = new ToastQueue();
		q.show('Zapisano');
		expect(q.items).toHaveLength(1);
		vi.advanceTimersByTime(toastDuration.success);
		expect(q.items).toHaveLength(0);
	});

	it('leaves time to press the button of a toast that has one', () => {
		const q = new ToastQueue();
		q.show('W archiwum', 'success', { label: 'Cofnij', run: () => {} });
		vi.advanceTimersByTime(toastDuration.success);
		expect(q.items).toHaveLength(1);
		vi.advanceTimersByTime(actionToastDuration);
		expect(q.items).toHaveLength(0);
	});

	it('keeps errors longer than successes', () => {
		expect(toastDuration.error).toBeGreaterThan(toastDuration.success);
	});

	it('replaces the same text instead of stacking it', () => {
		const q = new ToastQueue();
		q.show('Skopiowano');
		q.show('Skopiowano');
		expect(q.items).toHaveLength(1);
	});

	it('keeps at most four toasts', () => {
		const q = new ToastQueue();
		for (let i = 0; i < 6; i++) q.show(`Wiadomość ${i}`);
		expect(q.items.map((t) => t.text)).toEqual([
			'Wiadomość 2',
			'Wiadomość 3',
			'Wiadomość 4',
			'Wiadomość 5'
		]);
	});

	it('dismisses on demand', () => {
		const q = new ToastQueue();
		const id = q.show('Błąd', 'error');
		q.dismiss(id);
		expect(q.items).toHaveLength(0);
	});
});

describe('phraseMatches', () => {
	it('ignores case and surrounding spaces, Polish letters included', () => {
		expect(phraseMatches(' wysyłaj ', 'WYSYŁAJ')).toBe(true);
		expect(phraseMatches('WYSYLAJ', 'WYSYŁAJ')).toBe(false);
		expect(phraseMatches('', 'WYSYŁAJ')).toBe(false);
	});
});
