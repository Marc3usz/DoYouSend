import { listConversations } from '$lib/api/conversations';
import type { LayoutServerLoad } from './$types';
import { pageParam, stateParam, states, viewParam, views } from './format';

const PAGE_SIZE = 50;

export const load: LayoutServerLoad = async ({ url, fetch, locals, depends }) => {
	// Reloaded after every action and every few seconds while the inbox is open.
	depends('app:inbox');
	const isAdmin = locals.user?.role === 'admin';
	const page = pageParam(url.searchParams.get('strona'));
	const view = viewParam(url.searchParams.get('widok'), isAdmin);
	const state = stateParam(url.searchParams.get('stan'));
	const unread = url.searchParams.get('nieprzeczytane') === '1';
	const q = (url.searchParams.get('q') ?? '').trim().slice(0, 100);
	try {
		const conversations = await listConversations(
			{
				owner: views[view],
				state: state ? states[state] : undefined,
				unread,
				q: q || undefined,
				limit: PAGE_SIZE,
				offset: (page - 1) * PAGE_SIZE
			},
			fetch
		);
		return {
			isAdmin,
			page,
			pageSize: PAGE_SIZE,
			view,
			state,
			unread,
			q,
			conversations,
			failed: false
		};
	} catch {
		return {
			isAdmin,
			page,
			pageSize: PAGE_SIZE,
			view,
			state,
			unread,
			q,
			conversations: null,
			failed: true
		};
	}
};
