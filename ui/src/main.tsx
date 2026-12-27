import React from 'react';
import ReactDOM from 'react-dom/client';
import './index.css';
import App from './App';
import GuestModePage from './components/GuestModePage';

const isGuest = window.location.pathname.startsWith('/guest');

ReactDOM.createRoot(document.getElementById('root')!).render(
  <React.StrictMode>{isGuest ? <GuestModePage /> : <App />}</React.StrictMode>,
);
