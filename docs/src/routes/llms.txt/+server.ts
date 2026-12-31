import { resolve } from '$app/paths';
import { buildLlmsIndex } from '#lib/docs.server.ts';

export const prerender = true;

export function GET() {
	return new Response(
		buildLlmsIndex(
			(slug) => resolve('/docs/[slug]', { slug }),
			resolve('/llms-full.txt')
		),
		{
			headers: {
				'Content-Type': 'text/plain; charset=utf-8'
			}
		}
	);
}
