import adapter from '@sveltejs/adapter-static';
import { vitePreprocess } from '@sveltejs/vite-plugin-svelte';

function normalizeBasePath(raw) {
	if (!raw || raw === '/') return '';
	const withLeading = raw.startsWith('/') ? raw : `/${raw}`;
	return withLeading.replace(/\/+$/, '');
}

/** @type {import('@sveltejs/kit').Config} */
const config = {
	preprocess: vitePreprocess(),
	kit: {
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
	}
};

export default config;
