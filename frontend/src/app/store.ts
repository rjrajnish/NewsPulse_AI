import { configureStore } from '@reduxjs/toolkit';
import { useDispatch, useSelector } from 'react-redux';
import { api } from '../lib/api';
import { alertSlice, authSlice } from './slices';

export const makeStore = () => configureStore({
  reducer: { auth: authSlice.reducer, alerts: alertSlice.reducer, [api.reducerPath]: api.reducer },
  middleware: (d) => d().concat(api.middleware),
});

export const store = makeStore();
export type RootState = ReturnType<typeof store.getState>;
export const useAppDispatch = useDispatch.withTypes<typeof store.dispatch>();
export const useAppSelector = useSelector.withTypes<RootState>();
