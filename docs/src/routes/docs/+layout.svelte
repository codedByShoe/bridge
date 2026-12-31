<script lang="ts">
	import { resolve } from '$app/paths';
	import { page } from '$app/state';
	import type { Snippet } from 'svelte';
	import type { NavGroup } from '#lib/types.ts';

	interface Props {
		data: {
			navGroups: NavGroup[];
		};
		children: Snippet;
	}

	let { data, children }: Props = $props();
	let mobileOpen = $state(false);

	$effect(() => {
		const handler = (e: Event) => {
			const custom = e as CustomEvent<boolean>;
			mobileOpen = Boolean(custom.detail);
		};
		window.addEventListener('bridge:toggle-sidebar', handler);
		return () => window.removeEventListener('bridge:toggle-sidebar', handler);
	});
</script>

<div class="docs-shell">
	<aside
		class={['docs-sidebar', { 'mobile-open': mobileOpen }]}
		aria-label="Documentation chapters"
	>
		{#each data.navGroups as group (group.section)}
			<div class="nav-group">
				<h2 class="nav-group-title">{group.section}</h2>
				<ul class="nav-list">
					{#each group.items as item (item.slug)}
						<li>
							<a
								href={resolve('/docs/[slug]', { slug: item.slug })}
								class={[
									'nav-item-link',
									{ active: page.params.slug === item.slug }
								]}
								onclick={() => (mobileOpen = false)}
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
	</aside>

	{@render children()}
</div>
