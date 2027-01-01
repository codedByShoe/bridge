<script lang="ts">
	import { resolve } from '$app/paths';
	import type { DocPage } from '#lib/types.ts';

	interface Props {
		data: {
			doc: DocPage;
		};
	}

	let { data }: Props = $props();

	let activeHeadingId = $state('');
	let articleEl = $state<HTMLElement | null>(null);

	const h2Headings = $derived(data.doc.headings.filter((h) => h.level === 2));

	$effect(() => {
		// Re-bind heading observer whenever the current chapter changes
		const headings = data.doc.headings;
		if (!articleEl || headings.length === 0) {
			activeHeadingId = '';
			return;
		}

		activeHeadingId = headings[0].id;

		const elements = headings
			.map((h) => document.getElementById(h.id))
			.filter((el): el is HTMLElement => el !== null);

		const observer = new IntersectionObserver(
			(entries) => {
				for (const entry of entries) {
					if (entry.isIntersecting) {
						activeHeadingId = entry.target.id;
						break;
					}
				}
			},
			{
				rootMargin: '-80px 0px -70% 0px',
				threshold: 0
			}
		);

		for (const el of elements) {
			observer.observe(el);
		}

		return () => observer.disconnect();
	});

	async function handleArticleClick(e: MouseEvent) {
		const target = e.target as HTMLElement | null;
		const btn = target?.closest<HTMLButtonElement>('.copy-code-btn');
		if (!btn) return;

		const encoded = btn.dataset.code;
		if (!encoded) return;

		try {
			const bytes = Uint8Array.from(atob(encoded), (c) => c.charCodeAt(0));
			const decoded = new TextDecoder().decode(bytes);
			await navigator.clipboard.writeText(decoded);

			const label = btn.querySelector('.copy-label');
			btn.classList.add('copied');
			if (label) label.textContent = 'Copied';

			setTimeout(() => {
				btn.classList.remove('copied');
				if (label) label.textContent = 'Copy';
			}, 1600);
		} catch {
			// clipboard unavailable
		}
	}
</script>

<svelte:head>
	<title>{data.doc.title} — bridge Documentation</title>
	<meta name="description" content={data.doc.description} />
</svelte:head>

<!-- svelte-ignore a11y_click_events_have_key_events -->
<!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
<article class="docs-main" bind:this={articleEl} onclick={handleArticleClick}>
	<header class="doc-header">
		{#if data.doc.packageBadge}
			<div class="doc-eyebrow">
				<span class="doc-pkg-badge">github.com/codedbyshoe/bridge/{data.doc.packageBadge}</span>
			</div>
		{/if}
		<h1 class="doc-title">{data.doc.title}</h1>
		{#if data.doc.description}
			<p class="doc-lead">{data.doc.description}</p>
		{/if}
	</header>

	<!-- Only shown below the width where the right-hand TOC is visible (see app.css) -->
	{#if h2Headings.length > 1}
		<details class="chapter-jump">
			<summary class="chapter-jump-summary">
				<span>On this page</span>
				<span class="chapter-jump-count">{h2Headings.length} sections</span>
				<svg class="chapter-jump-chevron" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true">
					<path d="m6 9 6 6 6-6" />
				</svg>
			</summary>
			<ul class="chapter-jump-list">
				{#each h2Headings as h (h.id)}
					<li>
						<a href="#{h.id}" class="chapter-jump-link">
							<span class="chapter-jump-hash">#</span>
							<span>{h.text}</span>
						</a>
					</li>
				{/each}
			</ul>
		</details>
	{/if}

	<div class="prose">
		{@html data.doc.html}
	</div>

	<nav class="doc-pager" aria-label="Chapter pagination">
		{#if data.doc.prev}
			<a href={resolve('/docs/[slug]', { slug: data.doc.prev.slug })} class="pager-card prev">
				<span class="pager-dir">← Previous</span>
				<span class="pager-title">{data.doc.prev.title}</span>
			</a>
		{/if}
		{#if data.doc.next}
			<a href={resolve('/docs/[slug]', { slug: data.doc.next.slug })} class="pager-card next">
				<span class="pager-dir">Next →</span>
				<span class="pager-title">{data.doc.next.title}</span>
			</a>
		{/if}
	</nav>
</article>

<aside class="docs-toc" aria-label="On this page">
	{#if data.doc.headings.length > 0}
		<h2 class="toc-heading">On this page</h2>
		<ul class="toc-list">
			{#each data.doc.headings as heading (heading.id)}
				<li>
					<a
						href="#{heading.id}"
						class={[
							'toc-link',
							{
								'depth-3': heading.level === 3,
								active: activeHeadingId === heading.id
							}
						]}
					>
						{heading.text}
					</a>
				</li>
			{/each}
		</ul>
	{/if}
</aside>
