<script lang="ts">
	import { resolve } from '$app/paths';

	interface Props {
		data: {
			heroCodeHtml: string;
		};
	}

	let { data }: Props = $props();

	async function handleHeroClick(e: MouseEvent) {
		const target = e.target as HTMLElement | null;
		const btn = target?.closest<HTMLButtonElement>('.copy-code-btn');
		if (!btn?.dataset.code) return;

		try {
			const bytes = Uint8Array.from(atob(btn.dataset.code), (c) => c.charCodeAt(0));
			await navigator.clipboard.writeText(new TextDecoder().decode(bytes));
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
	<title>bridge — Go Web Toolkit for Humans & AI Agents</title>
	<meta
		name="description"
		content="Opinionated Go single-binary web toolkit and project scaffolder built for human readability and consistent AI-agent code generation."
	/>
</svelte:head>

<main class="hero-wrap">
	<section class="hero-grid">
		<div class="hero-copy">
			<div class="hero-kicker">Single Binary · Typed HTTP · Zero-Dep Core</div>
			<h1 class="hero-title">Web software shaped for humans and AI agents alike.</h1>
			<p class="hero-subtitle">
				<strong>bridge</strong> gives Go web applications one canonical way to route requests,
				validate inputs, render RFC&nbsp;9457 errors, run embedded <code>sqlc</code> +
				<code>goose</code> databases, and ship typed SvelteKit frontends inside a single executable.
			</p>
			<div class="hero-ctas">
				<a href={resolve('/docs/[slug]', { slug: 'introduction' })} class="btn-primary">
					Read the Documentation →
				</a>
				<a href={resolve('/docs/[slug]', { slug: 'routing' })} class="btn-secondary">
					Explore httpx
				</a>
			</div>
		</div>

		<!-- svelte-ignore a11y_click_events_have_key_events -->
		<!-- svelte-ignore a11y_no_static_element_interactions -->
		<div class="hero-code-col" onclick={handleHeroClick}>
			{@html data.heroCodeHtml}
		</div>
	</section>

	<section class="pillars-grid">
		<div class="pillar-card">
			<h3>One Canonical Handler Shape</h3>
			<p>
				Every typed route uses <code>func(ctx, *In) (*Out, error)</code>. Path, query, header,
				cookie, and strict <code>encoding/json/v2</code> bindings precompile once at startup and
				fail fast on typos.
			</p>
		</div>
		<div class="pillar-card">
			<h3>Compiler-Checked Validation</h3>
			<p>
				No cryptic struct-tag DSLs for AI agents to hallucinate. Validate inputs with plain Go
				boolean expressions via <code>v.Check(...)</code> and return aggregated RFC&nbsp;9457
				<code>422</code> errors automatically.
			</p>
		</div>
		<div class="pillar-card">
			<h3>True Single-Binary Stack</h3>
			<p>
				Built to embed <code>goose</code> SQL migrations and static + SEO-prerendered SvelteKit
				builds directly into one Go binary, bridged by zero-dependency TypeScript client generation.
			</p>
		</div>
	</section>
</main>
