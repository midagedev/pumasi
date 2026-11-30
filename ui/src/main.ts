import { mount } from "svelte";
import "./app.css";
import App from "./App.svelte";
import { start } from "./lib/data.svelte.ts";

mount(App, { target: document.getElementById("app")! });
start();
