import iconSvg from '#lib/assets/bridge-icon-winged-32.svg?raw';

export const prerender = true;

// The icon strokes with currentColor, which a favicon resolves to black: invisible
// on dark browser tabs. Give the root a color that follows the OS scheme
// (values mirror --text-primary in app.css).
const favicon = iconSvg.replace(
	/<svg\b[^>]*>/,
	(open) =>
		`${open}<style>svg{color:#161618}@media (prefers-color-scheme:dark){svg{color:#f3f4f6}}</style>`
);

export function GET() {
	return new Response(favicon, {
		headers: {
			'Content-Type': 'image/svg+xml'
		}
	});
}
