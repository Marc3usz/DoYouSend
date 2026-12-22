import { error } from '@sveltejs/kit';
import { listUsers, sendingConfig } from '$lib/api/admin';
import { ApiError } from '$lib/api/client';
import { getThread } from '$lib/api/conversations';
import type { PageServerLoad } from './$types';

export type StaffMember = { id: string; fullName: string };

export const load: PageServerLoad = async ({ params, fetch, locals, depends }) => {
	depends('app:thread');
	const isAdmin = locals.user?.role === 'admin';
	let thread;
	try {
		thread = await getThread(params.id, fetch);
	} catch (err) {
		// Someone else's conversation is a 404 too: the backend does not say it exists.
		if (err instanceof ApiError && err.status === 404) {
			error(404, 'Nie ma takiej rozmowy.');
		}
		error(502, 'Nie udało się wczytać rozmowy. Odśwież stronę.');
	}

	// Administrators can hand the thread over and, under DRY_RUN, simulate an answer.
	let staff: StaffMember[] = [];
	let dryRun = false;
	if (isAdmin) {
		const [users, config] = await Promise.allSettled([listUsers(fetch), sendingConfig(fetch)]);
		if (users.status === 'fulfilled') {
			staff = users.value
				.filter((u) => !u.disabled)
				.map((u) => ({ id: u.id, fullName: u.fullName }));
		}
		dryRun = config.status === 'fulfilled' && config.value.dryRun;
	}
	return { thread, isAdmin, staff, dryRun, me: locals.user?.id ?? '' };
};
