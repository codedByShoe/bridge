<script lang="ts">
	import '../app.css';
	import { resolve } from '$app/paths';
	import type { Snippet } from 'svelte';
	import SearchModal from '#lib/components/SearchModal.svelte';

	interface Props {
		children: Snippet;
	}

	let { children }: Props = $props();

	let searchOpen = $state(false);
	let mobileMenuOpen = $state(false);
	let theme = $state<'light' | 'dark'>('dark');

	$effect(() => {
		const current = document.documentElement.dataset.theme;
		theme = current === 'light' ? 'light' : 'dark';
	});

	function toggleTheme() {
		const next = theme === 'dark' ? 'light' : 'dark';
		theme = next;
		document.documentElement.dataset.theme = next;
		try {
			localStorage.setItem('bridge-docs-theme', next);
		} catch {
			// ignore storage restrictions
		}
	}

	function handleGlobalKeydown(e: KeyboardEvent) {
		if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
			e.preventDefault();
			searchOpen = !searchOpen;
			return;
		}
		if (
			e.key === '/' &&
			!searchOpen &&
			!(e.target instanceof HTMLInputElement || e.target instanceof HTMLTextAreaElement)
		) {
			e.preventDefault();
			searchOpen = true;
		}
	}
</script>

<svelte:window onkeydown={handleGlobalKeydown} />

<header class="site-header">
	<div class="site-header-inner">
		<div style="display: flex; align-items: center; gap: 0.75rem;">
			<button
				type="button"
				class="icon-btn mobile-menu-btn"
				aria-label="Toggle navigation menu"
				onclick={() => {
					mobileMenuOpen = !mobileMenuOpen;
					window.dispatchEvent(new CustomEvent('bridge:toggle-sidebar', { detail: mobileMenuOpen }));
				}}
			>
				<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
					<path d="M4 6h16M4 12h16M4 18h16" />
				</svg>
			</button>

			<a href={resolve('/')} class="brand-link">
				<span class="brand-mark">b</span>
				<span>bridge</span>
			</a>
			<span class="version-pill">v0.1 · Go 1.27+</span>
		</div>

		<div class="header-actions">
			<button type="button" class="search-trigger" onclick={() => (searchOpen = true)}>
				<svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
					<circle cx="11" cy="11" r="8" />
					<path d="m21 21-4.3-4.3" />
				</svg>
				<span>Search docs...</span>
				<span class="kbd-hint">⌘K</span>
			</button>

			<a href={resolve('/docs/[slug]', { slug: 'introduction' })} class="header-nav-link">Docs</a>
			<a href={resolve('/llms.txt')} class="header-nav-link">llms.txt</a>
			<a
				href="https://github.com/codedbyshoe/bridge"
				target="_blank"
				rel="noreferrer"
				class="header-nav-link"
			>
				GitHub
			</a>

			<button
				type="button"
				class="icon-btn"
				aria-label="Toggle color theme"
				onclick={toggleTheme}
			>
				{#if theme === 'dark'}
					<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
						<circle cx="12" cy="12" r="4" />
						<path d="M12 2v2M12 20v2m-7.07-14.93 1.41 1.41m11.32 11.32 1.41 1.41M2 12h2m16 0h2M6.34 17.66l-1.41 1.41M19.07 4.93l-1.41 1.41" />
					</svg>
				{:else}
					<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
						<path d="M12 3a6 6 0 0 0 9 9 9 9 0 1 1-9-9Z" />
					</svg>
				{/if}
			</button>
		</div>
	</div>
</header>

{@render children()}

<SearchModal open={searchOpen} onclose={() => (searchOpen = false)} />
