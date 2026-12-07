import { mount } from 'svelte';
import './app.css';
import App from './App.svelte';
import { getClient } from './lib/backend';

mount(App, { target: document.getElementById('app')!, props: { client: await getClient() } });
