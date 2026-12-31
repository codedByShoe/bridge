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
</script>

<div class="docs-shell">
	<aside class="docs-sidebar" aria-label="Documentation chapters">
		{#each data.navGroups as group (group.section)}
			<div class="nav-group">
				<h2 class="nav-group-title">{group.section}</h2>
				<ul class="nav-list">
					{#each group.items as item (item.slug)}
						<li>
							<a
								href={resolve('/docs/[slug]', { slug: item.slug })}
								class={['nav-item-link', { active: page.params.slug === item.slug }]}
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
