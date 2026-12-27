import React from 'react';
import ReactDOM from 'react-dom/client';
import './index.css';
import App from './App';
import GuestModePage from './components/GuestModePage';
import { ErrorBoundary } from './components/ErrorBoundary';

const isGuest = window.location.pathname.startsWith('/guest');

ReactDOM.createRoot(document.getElementById('root')!).render(
  <React.StrictMode>
    <ErrorBoundary>{isGuest ? <GuestModePage /> : <App />}</ErrorBoundary>
  </React.StrictMode>,
);
