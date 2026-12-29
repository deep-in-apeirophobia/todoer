import { mount } from "svelte";
import App from "./App.svelte";
import "./fonts.css";
import "./app.css";

mount(App, { target: document.getElementById("app")! });

if (import.meta.env.PROD && "serviceWorker" in navigator) {
	navigator.serviceWorker.register("/sw.js").catch((err) => console.warn("The app will not open offline:", err));
}
