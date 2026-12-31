export interface TocHeading {
	id: string;
	text: string;
	level: 2 | 3;
}

export interface DocMeta {
	slug: string;
	title: string;
	section: string;
	order: number;
	description: string;
	packageBadge?: string;
}

export interface NavGroup {
	section: string;
	items: DocMeta[];
}

export interface DocPage extends DocMeta {
	html: string;
	rawMarkdown: string;
	headings: TocHeading[];
	prev: DocMeta | null;
	next: DocMeta | null;
}

export interface SearchEntry {
	slug: string;
	pageTitle: string;
	section: string;
	heading: string;
	anchor: string;
	excerpt: string;
}
