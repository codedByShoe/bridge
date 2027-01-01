import fs from 'node:fs';
import path from 'node:path';
import { Marked } from 'marked';
import { createHighlighter, type Highlighter } from 'shiki';
import type { DocMeta, DocPage, NavGroup, SearchEntry, TocHeading } from './types';

const CONTENT_DIR = path.resolve(process.cwd(), 'content');

const SUPPORTED_LANGS = [
	'go',
	'svelte',
	'typescript',
	'ts',
	'javascript',
	'js',
	'sql',
	'bash',
	'sh',
	'shell',
	'json',
	'yaml',
	'html',
	'css',
	'text'
] as const;

let highlighterPromise: Promise<Highlighter> | null = null;

function getHighlighter(): Promise<Highlighter> {
	if (!highlighterPromise) {
		highlighterPromise = createHighlighter({
			themes: ['github-light-default', 'github-dark-default'],
			langs: ['go', 'svelte', 'typescript', 'javascript', 'sql', 'bash', 'json', 'yaml', 'html', 'css']
		});
	}
	return highlighterPromise;
}

interface RawDoc {
	meta: DocMeta;
	body: string;
}

function parseFrontmatter(raw: string, filename: string): RawDoc {
	const normalized = raw.replace(/\r\n/g, '\n');
	if (!normalized.startsWith('---\n')) {
		throw new Error(`Missing frontmatter in ${filename}`);
	}
	const endIdx = normalized.indexOf('\n---\n', 4);
	if (endIdx === -1) {
		throw new Error(`Unterminated frontmatter in ${filename}`);
	}

	const fmBlock = normalized.slice(4, endIdx);
	const body = normalized.slice(endIdx + 5).trim();
	const fields: Record<string, string> = {};

	for (const line of fmBlock.split('\n')) {
		const trimmed = line.trim();
		if (!trimmed || trimmed.startsWith('#')) continue;
		const colon = trimmed.indexOf(':');
		if (colon === -1) continue;
		const key = trimmed.slice(0, colon).trim();
		let val = trimmed.slice(colon + 1).trim();
		if ((val.startsWith('"') && val.endsWith('"')) || (val.startsWith("'") && val.endsWith("'"))) {
			val = val.slice(1, -1);
		}
		fields[key] = val;
	}

	if (!fields.slug || !fields.title || !fields.section) {
		throw new Error(`Frontmatter in ${filename} must define slug, title, and section`);
	}

	return {
		meta: {
			slug: fields.slug,
			title: fields.title,
			section: fields.section,
			order: Number(fields.order ?? 99),
			description: fields.description ?? '',
			packageBadge: fields.package || undefined
		},
		body
	};
}

function loadRawDocs(): RawDoc[] {
	if (!fs.existsSync(CONTENT_DIR)) {
		return [];
	}
	const files = fs
		.readdirSync(CONTENT_DIR)
		.filter((f) => f.endsWith('.md'))
		.sort();

	const docs = files.map((file) => {
		const fullPath = path.join(CONTENT_DIR, file);
		const raw = fs.readFileSync(fullPath, 'utf-8');
		return parseFrontmatter(raw, file);
	});

	return docs.sort((a, b) => a.meta.order - b.meta.order);
}

function slugifyHeading(text: string, seen: Map<string, number>): string {
	const plain = text
		.replace(/<[^>]+>/g, '')
		.replace(/`([^`]+)`/g, '$1')
		.replace(/&[a-z]+;/gi, '')
		.toLowerCase()
		.trim()
		.replace(/[^a-z0-9]+/g, '-')
		.replace(/^-+|-+$/g, '');

	const base = plain || 'section';
	const count = seen.get(base) ?? 0;
	seen.set(base, count + 1);
	return count === 0 ? base : `${base}-${count}`;
}

function escapeHtml(str: string): string {
	return str
		.replace(/&/g, '&amp;')
		.replace(/</g, '&lt;')
		.replace(/>/g, '&gt;')
		.replace(/"/g, '&quot;');
}

function parseCodeFenceMeta(info: string | undefined): { lang: string; title: string } {
	const raw = (info ?? '').trim();
	if (!raw) {
		return { lang: 'text', title: '' };
	}
	const spaceIdx = raw.search(/\s/);
	const langToken = (spaceIdx === -1 ? raw : raw.slice(0, spaceIdx)).toLowerCase();
	const rest = spaceIdx === -1 ? '' : raw.slice(spaceIdx + 1).trim();

	let title = '';
	const titleMatch = rest.match(/title=(?:"([^"]+)"|'([^']+)'|(\S+))/);
	if (titleMatch) {
		title = titleMatch[1] ?? titleMatch[2] ?? titleMatch[3] ?? '';
	}

	const langAliases: Record<string, string> = {
		sh: 'bash',
		shell: 'bash',
		ts: 'typescript',
		js: 'javascript',
		plaintext: 'text'
	};
	const mapped = langAliases[langToken] ?? langToken;
	const supported = (SUPPORTED_LANGS as readonly string[]).includes(mapped) ? mapped : 'text';

	return { lang: supported, title };
}

const CALLOUT_LABELS: Record<string, { label: string; kind: string }> = {
	NOTE: { label: 'Note', kind: 'note' },
	TIP: { label: 'Tip', kind: 'tip' },
	IMPORTANT: { label: 'Architectural Rule', kind: 'important' },
	WARNING: { label: 'Warning', kind: 'warning' }
};

async function renderMarkdown(markdown: string): Promise<{ html: string; headings: TocHeading[] }> {
	const highlighter = await getHighlighter();
	const headings: TocHeading[] = [];
	const seenIds = new Map<string, number>();

	const instance = new Marked({
		gfm: true,
		breaks: false
	});

	instance.use({
		renderer: {
			heading({ tokens, depth }) {
				const innerHtml = this.parser.parseInline(tokens);
				const plainText = innerHtml
					.replace(/<[^>]+>/g, '')
					.replace(/&#39;/g, "'")
					.replace(/&quot;/g, '"')
					.replace(/&amp;/g, '&')
					.replace(/&lt;/g, '<')
					.replace(/&gt;/g, '>');

				if (depth === 2 || depth === 3) {
					const id = slugifyHeading(plainText, seenIds);
					headings.push({ id, text: plainText, level: depth });
					return `<h${depth} id="${id}"><a class="heading-anchor" href="#${id}" aria-label="Link to ${escapeHtml(plainText)}"><span class="hash-mark">#</span>${innerHtml}</a></h${depth}>\n`;
				}
				const id = slugifyHeading(plainText, seenIds);
				return `<h${depth} id="${id}">${innerHtml}</h${depth}>\n`;
			},

			code({ text, lang: rawInfo }) {
				const { lang, title } = parseCodeFenceMeta(rawInfo);
				const highlighted =
					lang === 'text'
						? `<pre class="shiki"><code>${escapeHtml(text)}</code></pre>`
						: highlighter.codeToHtml(text, {
								lang,
								themes: {
									light: 'github-light-default',
									dark: 'github-dark-default'
								},
								defaultColor: false
							});

				const encoded = Buffer.from(text, 'utf-8').toString('base64');
				const headerLeft = title
					? `<span class="code-filename">${escapeHtml(title)}</span>`
					: `<span class="code-lang">${escapeHtml(lang)}</span>`;
				const langPill = title ? `<span class="code-lang-pill">${escapeHtml(lang)}</span>` : '';

				return `<div class="code-frame">
	<div class="code-header">
		<div class="code-header-meta">${headerLeft}${langPill}</div>
		<button type="button" class="copy-code-btn" data-code="${encoded}" aria-label="Copy code snippet">
			<span class="copy-label">Copy</span>
		</button>
	</div>
	<div class="code-body">${highlighted}</div>
</div>\n`;
			},

			blockquote({ tokens }) {
				const inner = this.parser.parse(tokens).trim();
				const match = inner.match(/^<p>\[!(NOTE|TIP|IMPORTANT|WARNING)\]\s*(?:<br\s*\/?>|\n)?([\s\S]*)/i);
				if (!match) {
					return `<blockquote class="editorial-quote">${inner}</blockquote>\n`;
				}
				const key = match[1].toUpperCase();
				const cfg = CALLOUT_LABELS[key] ?? CALLOUT_LABELS.NOTE;
				const restHtml = `<p>${match[2]}`;
				return `<aside class="callout callout-${cfg.kind}" role="note">
	<div class="callout-badge">${cfg.label}</div>
	<div class="callout-content">${restHtml}</div>
</aside>\n`;
			},

			// Explicit ARIA roles keep table semantics when small screens restyle
			// rows as stacked cards (display: block), and data-label carries each
			// column name onto its cells for those cards.
			table(token) {
				const labels: string[] = [];
				let headerCells = '';
				for (const cell of token.header) {
					const align = cell.align ? ` style="text-align:${cell.align}"` : '';
					const inner = this.parser.parseInline(cell.tokens);
					labels.push(inner.replace(/<[^>]+>/g, '').trim());
					headerCells += `<th role="columnheader"${align}>${inner}</th>`;
				}
				let bodyRows = '';
				for (const row of token.rows) {
					let rowCells = '';
					row.forEach((cell, i) => {
						const align = cell.align ? ` style="text-align:${cell.align}"` : '';
						// label is already HTML-escaped by marked's inline renderer
						const label = labels[i] ? ` data-label="${labels[i]}"` : '';
						rowCells += `<td role="cell"${label}${align}>${this.parser.parseInline(cell.tokens)}</td>`;
					});
					bodyRows += `<tr role="row">${rowCells}</tr>`;
				}
				const tbody = bodyRows ? `<tbody role="rowgroup">${bodyRows}</tbody>` : '';
				return `<div class="table-wrap"><table role="table"><thead role="rowgroup"><tr role="row">${headerCells}</tr></thead>${tbody}</table></div>\n`;
			}
		}
	});

	const html = await instance.parse(markdown);
	return { html, headings };
}

export async function renderCodeFrame(code: string, lang: string, title = ''): Promise<string> {
	const highlighter = await getHighlighter();
	const highlighted = highlighter.codeToHtml(code.trim(), {
		lang,
		themes: {
			light: 'github-light-default',
			dark: 'github-dark-default'
		},
		defaultColor: false
	});
	const encoded = Buffer.from(code.trim(), 'utf-8').toString('base64');
	const headerLeft = title
		? `<span class="code-filename">${escapeHtml(title)}</span>`
		: `<span class="code-lang">${escapeHtml(lang)}</span>`;
	const langPill = title ? `<span class="code-lang-pill">${escapeHtml(lang)}</span>` : '';

	return `<div class="code-frame" style="margin: 0;">
	<div class="code-header">
		<div class="code-header-meta">${headerLeft}${langPill}</div>
		<button type="button" class="copy-code-btn" data-code="${encoded}" aria-label="Copy code snippet">
			<span class="copy-label">Copy</span>
		</button>
	</div>
	<div class="code-body">${highlighted}</div>
</div>`;
}

export function getNavGroups(): NavGroup[] {
	const docs = loadRawDocs();
	const groups: NavGroup[] = [];
	const bySection = new Map<string, DocMeta[]>();

	for (const doc of docs) {
		let list = bySection.get(doc.meta.section);
		if (!list) {
			list = [];
			bySection.set(doc.meta.section, list);
			groups.push({ section: doc.meta.section, items: list });
		}
		list.push(doc.meta);
	}
	return groups;
}

export function getAllSlugs(): string[] {
	return loadRawDocs().map((d) => d.meta.slug);
}

export async function getDocBySlug(slug: string): Promise<DocPage | null> {
	const docs = loadRawDocs();
	const idx = docs.findIndex((d) => d.meta.slug === slug);
	if (idx === -1) return null;

	const target = docs[idx];
	const { html, headings } = await renderMarkdown(target.body);

	return {
		...target.meta,
		html,
		rawMarkdown: target.body,
		headings,
		prev: idx > 0 ? docs[idx - 1].meta : null,
		next: idx < docs.length - 1 ? docs[idx + 1].meta : null
	};
}

function stripMarkdown(md: string): string {
	return md
		.replace(/```[\s\S]*?```/g, ' ')
		.replace(/`([^`]+)`/g, '$1')
		.replace(/\[!(NOTE|TIP|IMPORTANT|WARNING)\]/gi, '')
		.replace(/\[([^\]]+)\]\([^)]+\)/g, '$1')
		.replace(/[#>*_~|-]/g, ' ')
		.replace(/\s+/g, ' ')
		.trim();
}

export function buildSearchIndex(): SearchEntry[] {
	const docs = loadRawDocs();
	const entries: SearchEntry[] = [];

	for (const doc of docs) {
		const seenIds = new Map<string, number>();
		const lines = doc.body.split('\n');

		let currentHeading = doc.meta.title;
		let currentAnchor = '';
		let buffer: string[] = [];
		let inFence = false;

		const flush = () => {
			const clean = stripMarkdown(buffer.join(' '));
			if (!clean && currentAnchor !== '') return;
			entries.push({
				slug: doc.meta.slug,
				pageTitle: doc.meta.title,
				section: doc.meta.section,
				heading: currentHeading,
				anchor: currentAnchor,
				excerpt: (clean || doc.meta.description).slice(0, 180)
			});
		};

		for (const line of lines) {
			if (line.trimStart().startsWith('```')) {
				inFence = !inFence;
				continue;
			}
			if (inFence) continue;

			const headingMatch = line.match(/^(#{2,3})\s+(.+)$/);
			if (headingMatch) {
				flush();
				const text = headingMatch[2].replace(/`([^`]+)`/g, '$1').trim();
				currentHeading = text;
				currentAnchor = slugifyHeading(text, seenIds);
				buffer = [];
			} else {
				buffer.push(line);
			}
		}
		flush();
	}

	return entries;
}

export function buildLlmsIndex(
	resolveDocUrl: (slug: string) => string = (s) => `/docs/${s}`,
	fullDocsUrl = '/llms-full.txt'
): string {
	const docs = loadRawDocs();
	const lines: string[] = [
		'# bridge (github.com/codedbyshoe/bridge)',
		'',
		'> Single-binary Go web application toolkit and project scaffolder designed for human readability and deterministic AI-agent code generation.',
		'',
		'## Documentation Chapters',
		''
	];

	for (const doc of docs) {
		lines.push(`- [${doc.meta.title}](${resolveDocUrl(doc.meta.slug)}): ${doc.meta.description}`);
	}

	lines.push('', '## Full Context Feed', '', `- [Complete Documentation (Single File)](${fullDocsUrl})`);
	return lines.join('\n') + '\n';
}

export function buildLlmsFull(): string {
	const docs = loadRawDocs();
	const parts: string[] = [
		'# bridge — Complete Technical Documentation',
		'Module: github.com/codedbyshoe/bridge',
		''
	];

	for (const doc of docs) {
		parts.push('---', '', `# ${doc.meta.title} (${doc.meta.section})`, '');
		if (doc.meta.description) {
			parts.push(`> ${doc.meta.description}`, '');
		}
		parts.push(doc.body, '');
	}

	return parts.join('\n');
}
