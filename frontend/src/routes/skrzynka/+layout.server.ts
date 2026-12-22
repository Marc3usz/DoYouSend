import { listConversations } from '$lib/api/conversations';
import type { LayoutServerLoad } from './$types';
import { listFilter, pageParam, stateParam, viewParam } from './format';

const PAGE_SIZE = 50;

export const load: LayoutServerLoad = async ({ url, fetch, locals }) => {
	const isAdmin = locals.user?.role === 'admin';
	const params = {
		page: pageParam(url.searchParams.get('strona')),
		pageSize: PAGE_SIZE,
		view: viewParam(url.searchParams.get('widok'), isAdmin),
		state: stateParam(url.searchParams.get('stan')),
		unread: url.searchParams.get('nieprzeczytane') === '1',
		q: (url.searchParams.get('q') ?? '').trim().slice(0, 100)
	};
	try {
		return {
			isAdmin,
			...params,
			conversations: await listConversations(listFilter(params), fetch)
		};
	} catch {
		return { isAdmin, ...params, conversations: null };
	}
};
