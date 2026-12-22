// Refreshing what is on the screen: the list, the open conversation and the
// badge in the menu each register how they load themselves again.
//
// Deliberately not invalidate(): when the network or the backend is away,
// SvelteKit answers a failed invalidation with a full page load, which would
// replace the inbox (and a reply being written) with an error page. It also
// aborts a navigation in progress. Here a failure leaves everything as it was.

const refreshers = new Set<() => Promise<unknown>>();

/** Registers a refresher; call in onMount, which unregisters it on the way out. */
export function onInboxRefresh(refresh: () => Promise<unknown>): () => void {
	refreshers.add(refresh);
	return () => void refreshers.delete(refresh);
}

/** Refreshes everything shown. Never rejects: the next round tries again. */
export async function refreshInbox(): Promise<void> {
	await Promise.allSettled([...refreshers].map((refresh) => refresh()));
}
