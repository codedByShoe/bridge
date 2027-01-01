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
			<h3>One way to write a handler</h3>
			<p>
				Every endpoint takes a typed input and returns a typed output. Code stays predictable, so
				it's easy for people and AI agents to read and write.
			</p>
		</div>
		<div class="pillar-card">
			<h3>Validation in plain Go</h3>
			<p>
				Check requests with ordinary Go code instead of special tag rules. Bad input gets a clear,
				consistent error response automatically.
			</p>
		</div>
		<div class="pillar-card">
			<h3>One binary to deploy</h3>
			<p>
				Built to ship your API, SvelteKit frontend, and database migrations as a single Go
				executable. Copy one file to a server and run it.
			</p>
		</div>
	</section>
</main>
