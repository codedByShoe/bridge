import { buildLlmsFull } from '#lib/docs.server.ts';

export const prerender = true;

export function GET() {
	return new Response(buildLlmsFull(), {
		headers: {
			'Content-Type': 'text/plain; charset=utf-8'
		}
	});
}
