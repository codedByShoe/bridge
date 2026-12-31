import { json } from '@sveltejs/kit';
import { buildSearchIndex } from '#lib/docs.server.ts';

export const prerender = true;

export function GET() {
	return json(buildSearchIndex());
}
