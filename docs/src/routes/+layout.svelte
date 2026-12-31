<script lang="ts">
	import '../app.css';
	import { resolve } from '$app/paths';
	import { page } from '$app/state';
	import type { Snippet } from 'svelte';
	import type { NavGroup } from '#lib/types.ts';
	import SearchModal from '#lib/components/SearchModal.svelte';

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

	// Lock background scroll while mobile drawer is open
	$effect(() => {
		if (!mobileMenuOpen) return;
		const prev = document.body.style.overflow;
		document.body.style.overflow = 'hidden';
		return () => {
			document.body.style.overflow = prev;
		};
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
				<span class="brand-mark">b</span>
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
