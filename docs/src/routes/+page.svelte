<script lang="ts">
	import { resolve } from '$app/paths';
</script>

<svelte:head>
	<title>bridge — Go 1.27+ Web Toolkit for Humans & AI Agents</title>
	<meta
		name="description"
		content="Opinionated Go 1.27+ single-binary web toolkit and project scaffolder built for human readability and consistent AI-agent code generation."
	/>
</svelte:head>

<main class="hero-wrap">
	<section class="hero-grid">
		<div>
			<div class="hero-kicker">Go 1.27+ · Single Binary · Zero-Dep Core</div>
			<h1 class="hero-title">Web software shaped for humans and AI agents alike.</h1>
			<p class="hero-subtitle">
				<strong>bridge</strong> gives Go 1.27+ web applications one canonical way to route requests,
				validate inputs, render RFC&nbsp;9457 errors, run embedded <code>sqlc</code> +
				<code>goose</code> databases, and ship typed SvelteKit frontends inside a single executable.
			</p>
			<div class="hero-ctas">
				<a href={resolve('/docs/[slug]', { slug: 'introduction' })} class="btn-primary">Read the Documentation →</a>
				<a href={resolve('/docs/[slug]', { slug: 'routing' })} class="btn-secondary">Explore httpx</a>
			</div>
		</div>

		<div class="code-frame" style="margin: 0;">
			<div class="code-header">
				<div class="code-header-meta">
					<span class="code-filename">internal/users/handler.go</span>
					<span class="code-lang-pill">go 1.27</span>
				</div>
			</div>
			<div class="code-body">
				<pre><code>r := httpx.New()
api := r.Group("/api/v1")

// Go 1.27 generic methods directly on *Router and *Group
api.Post("/users", createUser)

func createUser(ctx context.Context, in *CreateUserInput) (*CreateUserOutput, error) &#123;
	user, err := queries.CreateUser(ctx, in.Body.Email)
	if errors.Is(err, ErrDuplicateEmail) &#123;
		return nil, httpx.Conflict("email is already registered")
	&#125;
	if err != nil &#123;
		return nil, err // Logged via slog, masked as safe 500 Problem JSON
	&#125;
	return &amp;CreateUserOutput&#123;
		Status: http.StatusCreated,
		Body:   user,
	&#125;, nil
&#125;</code></pre>
			</div>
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
