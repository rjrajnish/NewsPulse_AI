export interface User { id: number; email: string; role: 'editor' | 'admin' }
export interface Session { access_token: string; expires_in: number; user: User }
export interface List<T> { data: T[] }
export interface Story {
  id: number; title: string; article_count: number; source_count: number;
  trend_score: number; first_seen_at: string; last_seen_at: string;
}
export interface StoryPage { data: Story[]; next_cursor: string | null }
export interface StoryArticle {
  id: number; title: string; url: string; excerpt: string; language: string;
  published_at: string; source_id: number; source_name: string;
}
export interface StoryDetail extends Story { articles: StoryArticle[] }
export interface SearchHit {
  article_id: number; title: string; url: string; publisher: string; source_id: number;
  language: string; published_at: string; excerpt: string;
}
export interface Citation { id: number; article_id: number; title: string; url: string; publisher: string; published_at: string }
export interface Conversation { id: number; title: string; created_at: string }
export interface Message { id: number; role: 'user' | 'assistant'; content: string; citations: Citation[] }
export interface Alert { id: number; story_id: number; title: string; score: number; created_at?: string }
export interface Paragraph { text: string; citations: number[] }
export interface DraftContent {
  headlines: string[]; brief: Paragraph[]; meta_title: string; meta_description: string; keywords: string[];
}
export interface DraftBody extends DraftContent { sources: Citation[]; json_ld: Record<string, unknown> }
export type Verdict = 'supported' | 'contradicted' | 'not_found';
export interface FactCheck {
  checked_at: string;
  claims: { claim: string; verdict: Verdict; explanation: string; sources: Citation[] }[];
}
export interface Draft {
  id: number; story_id: number; language: string; version: number; body: DraftBody;
  fact_check: FactCheck | null; prompt_version: string; created_at: string;
}
export interface Source {
  id: number; name: string; feed_url: string; language: string; poll_seconds: number;
  failure_count: number; next_fetch_at: string; is_active: boolean;
}
export type SourceInput = Partial<Pick<Source, 'name' | 'feed_url' | 'language' | 'poll_seconds' | 'is_active'>>;
export interface ManagedUser { id: number; email: string; role: User['role']; daily_token_limit: number; tokens_today: number }
export interface UsageRow {
  day: string; feature: string; provider: string; model: string; calls: number;
  input_tokens: number; output_tokens: number; cost_usd: number; avg_latency_ms: number;
}
