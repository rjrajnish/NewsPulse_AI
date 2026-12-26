import { useEffect } from 'react';
import { useStore } from 'react-redux';
import { alertActions } from '../app/slices';
import { useAppDispatch, type RootState } from '../app/store';
import { api } from '../lib/api';
import type { Alert } from '../types';

const BATCH_MS = 250;
const MAX_WAIT_MS = 30_000;

/** Keeps one WebSocket open. After every connect it asks for the alerts it missed. */
export function useLiveAlerts() {
  const dispatch = useAppDispatch();
  const store = useStore<RootState>();

  useEffect(() => {
    let stopped = false;
    let socket: WebSocket | null = null;
    let retry: ReturnType<typeof setTimeout> | undefined;
    let flush: ReturnType<typeof setTimeout> | undefined;
    let attempt = 0;
    let queue: Alert[] = [];

    const add = (alerts: Alert[]) => {
      queue.push(...alerts);
      if (queue.length === 0) return;
      flush ??= setTimeout(() => {
        flush = undefined;
        dispatch(alertActions.received(queue));
        queue = [];
        dispatch(api.util.invalidateTags(['Stories']));
      }, BATCH_MS);
    };
    const again = () => {
      dispatch(alertActions.connection(false));
      if (stopped) return;
      const wait = Math.min(1000 * 2 ** attempt++, MAX_WAIT_MS);
      retry = setTimeout(() => void connect(), wait / 2 + Math.random() * (wait / 2));
    };
    const catchUp = async () => {
      const last = store.getState().alerts.items[0]?.id ?? null;
      const missed = await dispatch(api.endpoints.alerts.initiate(last, { forceRefetch: true, subscribe: false }));
      if (!stopped && missed.data) add(missed.data.data);
    };
    const connect = async () => {
      const ticket = await dispatch(api.endpoints.wsTicket.initiate());
      if (stopped) return;
      if (!ticket.data) return again();
      const scheme = location.protocol === 'https:' ? 'wss' : 'ws';
      socket = new WebSocket(`${scheme}://${location.host}/ws?ticket=${encodeURIComponent(ticket.data.ticket)}`);
      socket.onopen = () => {
        attempt = 0;
        dispatch(alertActions.connection(true));
        void catchUp(); // After opening, so nothing falls between the two.
      };
      socket.onmessage = (m: MessageEvent<string>) => {
        const ev = JSON.parse(m.data) as { type: string; id: number; data: Omit<Alert, 'id'> };
        if (ev.type === 'trend.alert') add([{ id: ev.id, ...ev.data }]);
      };
      socket.onclose = again;
    };
    void connect();
    return () => {
      stopped = true;
      clearTimeout(retry);
      clearTimeout(flush);
      if (socket) { socket.onclose = null; socket.close(); }
    };
  }, [dispatch, store]);
}
