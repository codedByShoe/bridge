import { error } from '@sveltejs/kit';
import { getAllSlugs, getDocBySlug } from '$lib/docs.server';

export const prerender = true;

export function entries() {
	return getAllSlugs().map((slug) => ({ slug }));
}

export async function load({ params }) {
	const doc = await getDocBySlug(params.slug);
	if (!doc) {
		error(404, `Documentation chapter "${params.slug}" not found`);
	}
	return { doc };
}
