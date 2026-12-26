import {
  createApi, fetchBaseQuery, type BaseQueryFn, type FetchArgs, type FetchBaseQueryError,
} from '@reduxjs/toolkit/query/react';
import { signedIn, signedOutNow, type authSlice } from '../app/slices';
import type {
  Alert, Conversation, Draft, DraftContent, List, ManagedUser, Message, SearchHit, Session, Source, SourceInput,
  StoryDetail, StoryPage, UsageRow,
} from '../types';
import { refreshSession } from './session';

type AuthRoot = { auth: ReturnType<typeof authSlice.reducer> };

const rawQuery = fetchBaseQuery({
  baseUrl: '/api/v1',
  prepareHeaders: (headers, { getState }) => {
    const { token } = (getState() as AuthRoot).auth;
    if (token) headers.set('Authorization', `Bearer ${token}`);
  },
});

const baseQuery: BaseQueryFn<string | FetchArgs, unknown, FetchBaseQueryError> = async (args, api, extra) => {
  const result = await rawQuery(args, api, extra);
  const url = typeof args === 'string' ? args : args.url;
  if (result.error?.status !== 401 || url.startsWith('/auth/login')) return result;
  try {
    const session = await refreshSession();
    if (!session) {
      api.dispatch(signedOutNow());
      return result;
    }
    api.dispatch(signedIn(session));
  } catch {
    return result; // The server is unreachable. Keep the session and show the error.
  }
  return rawQuery(args, api, extra);
};

export interface SearchArgs { q: string; from: string; to: string; language: string }

const params = (o: Record<string, string>) => Object.fromEntries(Object.entries(o).filter(([, v]) => v !== ''));

export const api = createApi({
  reducerPath: 'api',
  baseQuery,
  tagTypes: ['Stories', 'Drafts', 'Conversations', 'Sources', 'Users'],
  endpoints: (b) => ({
    login: b.mutation<Session, { email: string; password: string }>({ query: (body) => ({ url: '/auth/login', method: 'POST', body }) }),
    logout: b.mutation<null, void>({ query: () => ({ url: '/auth/logout', method: 'POST' }) }),

    stories: b.infiniteQuery<StoryPage, { sort: string; language: string }, string>({
      infiniteQueryOptions: { initialPageParam: '', getNextPageParam: (last) => last.next_cursor ?? undefined },
      query: ({ queryArg, pageParam }) => ({ url: '/stories', params: params({ ...queryArg, cursor: pageParam }) }),
      providesTags: ['Stories'],
    }),
    story: b.query<StoryDetail, number>({ query: (id) => `/stories/${id}`, providesTags: ['Stories'] }),
    alerts: b.query<List<Alert>, number | null>({ query: (after) => ({ url: '/alerts', params: after === null ? {} : { after_id: after } }) }),
    wsTicket: b.mutation<{ ticket: string }, void>({ query: () => ({ url: '/ws-ticket', method: 'POST' }) }),
    search: b.query<List<SearchHit> & { degraded: boolean }, SearchArgs>({ query: (a) => ({ url: '/search', params: params({ ...a }) }) }),

    conversations: b.query<List<Conversation>, void>({ query: () => '/conversations', providesTags: ['Conversations'] }),
    messages: b.query<List<Message>, number>({ query: (id) => `/conversations/${id}/messages` }),

    drafts: b.query<List<Draft>, number>({ query: (storyId) => `/stories/${storyId}/drafts`, providesTags: ['Drafts'] }),
    draft: b.query<Draft, number>({ query: (id) => `/drafts/${id}`, providesTags: ['Drafts'] }),
    createDraft: b.mutation<Draft, { storyId: number; language: string }>({
      query: ({ storyId, language }) => ({ url: `/stories/${storyId}/drafts`, method: 'POST', body: { language } }), invalidatesTags: ['Drafts'],
    }),
    saveDraft: b.mutation<Draft, { id: number; content: DraftContent }>({
      query: ({ id, content }) => ({ url: `/drafts/${id}/versions`, method: 'POST', body: content }), invalidatesTags: ['Drafts'],
    }),
    factCheck: b.mutation<Draft, number>({ query: (id) => ({ url: `/drafts/${id}/fact-check`, method: 'POST' }), invalidatesTags: ['Drafts'] }),

    sources: b.query<List<Source>, void>({ query: () => '/admin/sources', providesTags: ['Sources'] }),
    addSource: b.mutation<Source, SourceInput>({ query: (body) => ({ url: '/admin/sources', method: 'POST', body }), invalidatesTags: ['Sources'] }),
    editSource: b.mutation<Source, SourceInput & { id: number }>({
      query: ({ id, ...body }) => ({ url: `/admin/sources/${id}`, method: 'PATCH', body }), invalidatesTags: ['Sources'],
    }),
    usage: b.query<List<UsageRow>, { from: string; to: string }>({ query: (a) => ({ url: '/admin/usage', params: params({ ...a }) }) }),
    users: b.query<List<ManagedUser>, void>({ query: () => '/admin/users', providesTags: ['Users'] }),
    addUser: b.mutation<ManagedUser, { email: string; password: string; role: string }>({
      query: (body) => ({ url: '/admin/users', method: 'POST', body }), invalidatesTags: ['Users'],
    }),
    editUser: b.mutation<ManagedUser, { id: number; role?: string; daily_token_limit?: number }>({
      query: ({ id, ...body }) => ({ url: `/admin/users/${id}`, method: 'PATCH', body }), invalidatesTags: ['Users'],
    }),
  }),
});

/** Reads the message from the API's standard error body. */
export function errorMessage(err: unknown): string {
  if (typeof err === 'object' && err !== null && 'data' in err) {
    const body = err.data as { error?: { message?: string } } | undefined;
    if (body?.error?.message) return body.error.message;
  }
  return 'Could not reach the server. Try again.';
}
