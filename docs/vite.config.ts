import adapter from '@sveltejs/adapter-static';
import { sveltekit } from '@sveltejs/kit/vite';
import { defineConfig } from 'vite';

function normalizeBasePath(raw: string | undefined): '' | `/${string}` {
	if (!raw || raw === '/') return '';
	const withLeading = raw.startsWith('/') ? raw : `/${raw}`;
	const trimmed = withLeading.replace(/\/+$/, '');
	return trimmed === '' ? '' : (trimmed as `/${string}`);
}

export default defineConfig({
	plugins: [
		sveltekit({
			adapter: adapter({
				pages: 'build',
				assets: 'build',
				fallback: '404.html',
				precompress: false,
				strict: true
			}),
			paths: {
				base: normalizeBasePath(process.env.BASE_PATH)
			},
			prerender: {
				handleHttpError: 'fail',
				handleMissingId: 'warn'
			}
		})
	]
});
