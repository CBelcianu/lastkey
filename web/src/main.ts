import { mount } from 'svelte'
import App from './App.svelte'
import './app.css'
import { account } from './lib/account.svelte'

account.load()

export default mount(App, { target: document.getElementById('app')! })
