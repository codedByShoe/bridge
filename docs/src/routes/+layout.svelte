<script lang="ts">
	import '../app.css';
	import { resolve } from '$app/paths';
	import { page } from '$app/state';
	import type { Snippet } from 'svelte';
	import type { NavGroup } from '#lib/types.ts';
	import SearchModal from '#lib/components/SearchModal.svelte';
	import logoSvg from '#lib/assets/bridge-logo-128.svg?raw';

	interface Props {
		data: {
			navGroups: NavGroup[];
		};
		children: Snippet;
	}

	let { data, children }: Props = $props();

	let searchOpen = $state(false);
	let mobileMenuOpen = $state(false);
	let theme = $state<'light' | 'dark'>('dark');

	$effect(() => {
		const current = document.documentElement.dataset.theme;
		theme = current === 'light' ? 'light' : 'dark';
	});

	// Close mobile drawer automatically whenever the route changes
	$effect(() => {
		void page.url.pathname;
		mobileMenuOpen = false;
	});

	// Lock background scroll while mobile drawer is open. Lock <html>, not <body>:
	// app.css sets overflow-x: clip on html, so body's overflow no longer propagates
	// to the viewport, and overflow: hidden on body would turn it into its own scroll
	// container, un-sticking the sticky header.
	$effect(() => {
		if (!mobileMenuOpen) return;
		const root = document.documentElement;
		const prev = root.style.overflow;
		root.style.overflow = 'hidden';
		return () => {
			root.style.overflow = prev;
		};
	});

	function toggleTheme() {
		const next = theme === 'dark' ? 'light' : 'dark';
		theme = next;
		document.documentElement.dataset.theme = next;
		// Keep mobile browser chrome in step with the page (values mirror --bg-page)
		document
			.querySelector('meta[name="theme-color"]')
			?.setAttribute('content', next === 'dark' ? '#0e1013' : '#fcfcfb');
		try {
			localStorage.setItem('bridge-docs-theme', next);
		} catch {
			// ignore storage restrictions
		}
	}

	function handleGlobalKeydown(e: KeyboardEvent) {
		if (e.key === 'Escape' && mobileMenuOpen) {
			mobileMenuOpen = false;
			return;
		}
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

<svelte:head>
	<link rel="icon" type="image/svg+xml" href={resolve('/favicon.svg')} />
</svelte:head>

<header class="site-header">
	<div class="site-header-inner">
		<div class="header-left">
			<button
				type="button"
				class="icon-btn mobile-menu-btn"
				aria-label={mobileMenuOpen ? 'Close navigation menu' : 'Open navigation menu'}
				aria-expanded={mobileMenuOpen}
				onclick={() => (mobileMenuOpen = !mobileMenuOpen)}
			>
				{#if mobileMenuOpen}
					<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
						<path d="M18 6 6 18M6 6l12 12" />
					</svg>
				{:else}
					<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
						<path d="M4 6h16M4 12h16M4 18h16" />
					</svg>
				{/if}
			</button>

			<a href={resolve('/')} class="brand-link">
				<!-- Inlined so the line art strokes with the theme's text color -->
				<span class="brand-mark" aria-hidden="true">{@html logoSvg}</span>
				<span>bridge</span>
			</a>
			<span class="version-pill">v0.1</span>
		</div>

		<div class="header-actions">
			<button
				type="button"
				class="search-trigger"
				aria-label="Search documentation"
				onclick={() => (searchOpen = true)}
			>
				<svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
					<circle cx="11" cy="11" r="8" />
					<path d="m21 21-4.3-4.3" />
				</svg>
				<span class="search-trigger-label">Search docs...</span>
				<span class="kbd-hint">⌘K</span>
			</button>

			<a href={resolve('/docs/[slug]', { slug: 'introduction' })} class="header-nav-link">Docs</a>
			<a href={resolve('/llms.txt')} class="header-nav-link">llms.txt</a>
			<a
				href="https://github.com/codedbyshoe/bridge"
				target="_blank"
				rel="noreferrer"
				class="icon-btn"
				aria-label="bridge on GitHub"
				title="GitHub"
			>
				<svg width="16" height="16" viewBox="0 0 16 16" fill="currentColor" aria-hidden="true">
					<path d="M8 0c4.42 0 8 3.58 8 8a8.013 8.013 0 0 1-5.45 7.59c-.4.08-.55-.17-.55-.38 0-.27.01-1.13.01-2.2 0-.75-.25-1.23-.54-1.48 1.78-.2 3.65-.88 3.65-3.95 0-.88-.31-1.59-.82-2.15.08-.2.36-1.02-.08-2.12 0 0-.67-.22-2.2.82-.64-.18-1.32-.27-2-.27-.68 0-1.36.09-2 .27-1.53-1.03-2.2-.82-2.2-.82-.44 1.1-.16 1.92-.08 2.12-.51.56-.82 1.28-.82 2.15 0 3.06 1.86 3.75 3.64 3.95-.23.2-.44.55-.51 1.07-.46.21-1.61.55-2.33-.66-.15-.24-.6-.83-1.23-.82-.67.01-.27.38.01.53.34.19.73.9.82 1.13.16.45.68 1.31 2.69.94 0 .67.01 1.3.01 1.49 0 .21-.15.45-.55.38A7.995 7.995 0 0 1 0 8c0-4.42 3.58-8 8-8Z" />
				</svg>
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

{#if mobileMenuOpen}
	<!-- svelte-ignore a11y_no_static_element_interactions -->
	<!-- svelte-ignore a11y_click_events_have_key_events -->
	<div
		class="mobile-drawer-backdrop"
		onclick={(e) => {
			if (e.target === e.currentTarget) mobileMenuOpen = false;
		}}
	>
		<nav class="mobile-drawer" aria-label="Mobile documentation navigation">
			{#each data.navGroups as group (group.section)}
				<div class="nav-group">
					<h2 class="nav-group-title">{group.section}</h2>
					<ul class="nav-list">
						{#each group.items as item (item.slug)}
							<li>
								<a
									href={resolve('/docs/[slug]', { slug: item.slug })}
									class={['nav-item-link', { active: page.params.slug === item.slug }]}
									onclick={() => (mobileMenuOpen = false)}
								>
									<span>{item.title}</span>
									{#if item.packageBadge}
										<span class="nav-pkg-tag">{item.packageBadge}</span>
									{/if}
								</a>
							</li>
						{/each}
					</ul>
				</div>
			{/each}

			<div class="mobile-drawer-footer">
				<a href={resolve('/llms.txt')} class="nav-item-link" onclick={() => (mobileMenuOpen = false)}>
					<span>llms.txt</span>
				</a>
				<a
					href="https://github.com/codedbyshoe/bridge"
					target="_blank"
					rel="noreferrer"
					class="nav-item-link"
					onclick={() => (mobileMenuOpen = false)}
				>
					<span>GitHub Repository ↗</span>
				</a>
			</div>
		</nav>
	</div>
{/if}

{@render children()}

<SearchModal open={searchOpen} onclose={() => (searchOpen = false)} />
