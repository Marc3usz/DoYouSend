import {
	listChannelPauses,
	listInboundEvents,
	type InboundEventState
} from '$lib/api/conversations';
import { pageParam } from '$lib/format/text';
import type { PageServerLoad } from './$types';

const PAGE_SIZE = 50;
const states: InboundEventState[] = ['pending', 'retry', 'done', 'dead'];

export const load: PageServerLoad = async ({ url, fetch }) => {
	const page = pageParam(url.searchParams.get('strona'));
	const raw = url.searchParams.get('stan');
	const state = states.find((s) => s === raw);
	const pauses = listChannelPauses(fetch).catch(() => null);
	try {
		const events = await listInboundEvents(
			{ state, limit: PAGE_SIZE, offset: (page - 1) * PAGE_SIZE },
			fetch
		);
		return { page, pageSize: PAGE_SIZE, state, events, pauses: await pauses, failed: false };
	} catch {
		return { page, pageSize: PAGE_SIZE, state, events: null, pauses: await pauses, failed: true };
	}
};
