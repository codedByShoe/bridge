import { base } from '$app/paths';
import { buildLlmsIndex } from '$lib/docs.server';

export const prerender = true;

export function GET() {
	return new Response(buildLlmsIndex(base), {
		headers: {
			'Content-Type': 'text/plain; charset=utf-8'
		}
	});
}
