import { json } from '@sveltejs/kit';
import { buildSearchIndex } from '$lib/docs.server';

export const prerender = true;

export function GET() {
	return json(buildSearchIndex());
}
