import { getNavGroups } from '$lib/docs.server';

export const prerender = true;

export function load() {
	return {
		navGroups: getNavGroups()
	};
}
