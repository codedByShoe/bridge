<script lang="ts">
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import type { SearchEntry } from '#lib/types.ts';

	interface Props {
		open: boolean;
		onclose: () => void;
	}

	let { open, onclose }: Props = $props();

	let query = $state('');
	let entries = $state<SearchEntry[]>([]);
	let loaded = $state(false);
	let selectedIdx = $state(0);
	let inputEl = $state<HTMLInputElement | null>(null);

	$effect(() => {
		if (open) {
			query = '';
			selectedIdx = 0;
			if (!loaded) {
				fetch(resolve('/search-index.json'))
					.then((r) => r.json())
					.then((data: SearchEntry[]) => {
						entries = data;
						loaded = true;
					})
					.catch(() => {
						loaded = true;
					});
			}
			queueMicrotask(() => inputEl?.focus());
		}
	});

	const results = $derived.by(() => {
		const q = query.trim().toLowerCase();
		if (!q) {
			return entries.filter((e) => e.anchor === '').slice(0, 8);
		}

		const scored: { entry: SearchEntry; score: number }[] = [];
		for (const entry of entries) {
			const headingLower = entry.heading.toLowerCase();
			const titleLower = entry.pageTitle.toLowerCase();
			const excerptLower = entry.excerpt.toLowerCase();

			let score = 0;
			if (headingLower === q) score += 100;
			else if (headingLower.startsWith(q)) score += 60;
			else if (headingLower.includes(q)) score += 40;

			if (titleLower.includes(q)) score += 25;
			if (excerptLower.includes(q)) score += 15;

			if (score > 0) {
				scored.push({ entry, score });
			}
		}

		scored.sort((a, b) => b.score - a.score);
		return scored.slice(0, 10).map((s) => s.entry);
	});

	function selectResult(entry: SearchEntry) {
		const pageUrl = resolve('/docs/[slug]', { slug: entry.slug });
		const target = entry.anchor ? `${pageUrl}#${entry.anchor}` : pageUrl;
		onclose();
		goto(target);
	}

	function handleKeydown(e: KeyboardEvent) {
		if (e.key === 'Escape') {
			e.preventDefault();
			onclose();
		} else if (e.key === 'ArrowDown') {
			e.preventDefault();
			if (results.length > 0) {
				selectedIdx = (selectedIdx + 1) % results.length;
			}
		} else if (e.key === 'ArrowUp') {
			e.preventDefault();
			if (results.length > 0) {
				selectedIdx = (selectedIdx - 1 + results.length) % results.length;
			}
		} else if (e.key === 'Enter' && results[selectedIdx]) {
			e.preventDefault();
			selectResult(results[selectedIdx]);
		}
	}
</script>

{#if open}
	<!-- svelte-ignore a11y_no_static_element_interactions -->
	<div
		class="search-backdrop"
		onmousedown={(e) => {
			if (e.target === e.currentTarget) onclose();
		}}
		onkeydown={handleKeydown}
	>
		<div class="search-dialog" role="dialog" aria-modal="true" aria-label="Search documentation">
			<div class="search-input-row">
				<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
					<circle cx="11" cy="11" r="8" />
					<path d="m21 21-4.3-4.3" />
				</svg>
				<input
					bind:this={inputEl}
					class="search-input"
					type="search"
					placeholder="Search guides, packages, types, and examples..."
					value={query}
					oninput={(e) => {
						query = e.currentTarget.value;
						selectedIdx = 0;
					}}
				/>
				<span class="kbd-hint">ESC</span>
			</div>

			{#if results.length === 0}
				<div class="search-empty">
					{loaded ? `No matches for "${query}"` : 'Loading index...'}
				</div>
			{:else}
				<ul class="search-results">
					{#each results as item, i (`${item.slug}#${item.anchor}-${i}`)}
						<li>
							<button
								type="button"
								class={['search-result-btn', { selected: i === selectedIdx }]}
								onmouseenter={() => (selectedIdx = i)}
								onclick={() => selectResult(item)}
							>
								<span class="search-result-crumb">{item.section} / {item.pageTitle}</span>
								<span class="search-result-heading">{item.heading}</span>
								{#if item.excerpt}
									<span class="search-result-excerpt">{item.excerpt}</span>
								{/if}
							</button>
						</li>
					{/each}
				</ul>
			{/if}
		</div>
	</div>
{/if}
