import { getNavGroups } from '#lib/docs.server.ts';

export const prerender = true;

export function load() {
	return {
		navGroups: getNavGroups()
	};
}
