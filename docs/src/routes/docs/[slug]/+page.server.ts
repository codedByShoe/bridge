import { error } from '@sveltejs/kit';
import { getAllSlugs, getDocBySlug } from '#lib/docs.server.ts';
import type { EntryGenerator, PageServerLoad } from './$types';

export const prerender = true;

export const entries: EntryGenerator = () => {
	return getAllSlugs().map((slug) => ({ slug }));
};

export const load: PageServerLoad = async ({ params }) => {
	const doc = await getDocBySlug(params.slug);
	if (!doc) {
		error(404, `Documentation chapter "${params.slug}" not found`);
	}
	return { doc };
};
