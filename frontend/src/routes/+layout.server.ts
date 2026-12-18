import { unreadCount } from '$lib/api/conversations';
import type { LayoutServerLoad } from './$types';

export const load: LayoutServerLoad = async ({ locals, fetch, depends }) => {
	// Pages that read a conversation call invalidate('app:unread').
	depends('app:unread');
	// The badge on "Skrzynka"; a backend hiccup must not break every page.
	let unread = 0;
	if (locals.user) {
		try {
			unread = await unreadCount(fetch);
		} catch {
			unread = 0;
		}
	}
	return { user: locals.user, unread };
};
