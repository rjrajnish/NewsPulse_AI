import { createSlice, type PayloadAction } from '@reduxjs/toolkit';
import type { Alert, Session, User } from '../types';

interface AuthState { status: 'loading' | 'in' | 'out'; token: string | null; user: User | null }
const signedOut: AuthState = { status: 'out', token: null, user: null };

// The access token lives in memory only. The HttpOnly cookie restores the session after a reload.
export const authSlice = createSlice({
  name: 'auth',
  initialState: { ...signedOut, status: 'loading' } as AuthState,
  reducers: {
    signedIn: (_, { payload }: PayloadAction<Session>): AuthState => ({ status: 'in', token: payload.access_token, user: payload.user }),
    signedOutNow: () => signedOut,
  },
});

interface AlertState { items: Alert[]; connected: boolean }
const MAX_ALERTS = 50;

export const alertSlice = createSlice({
  name: 'alerts',
  initialState: { items: [], connected: false } as AlertState,
  reducers: {
    received: (s, { payload }: PayloadAction<Alert[]>) => {
      const byId = new Map([...s.items, ...payload].map((a) => [a.id, a]));
      s.items = [...byId.values()].sort((a, b) => b.id - a.id).slice(0, MAX_ALERTS);
    },
    connection: (s, { payload }: PayloadAction<boolean>) => { s.connected = payload; },
    cleared: () => ({ items: [], connected: false }),
  },
});

export const { signedIn, signedOutNow } = authSlice.actions;
export const alertActions = alertSlice.actions;
