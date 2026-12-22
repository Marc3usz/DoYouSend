import { createContext } from 'svelte';
import type { ConversationSummary } from '$lib/api/conversations';

/** The conversations in the list right now, for the thread open beside it. */
export const [listedConversations, provideListedConversations] =
	createContext<() => ConversationSummary[]>();
