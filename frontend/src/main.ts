import { mount } from "svelte";
import "./app.css";
import App from "./App.svelte";
import DownloadWindow from "./components/DownloadWindow.svelte";
import { theme } from "./lib/theme.svelte";
import { isMac } from "./lib/platform";

theme.init(); // apply the saved theme before the first paint
// On a Mac the window's own buttons sit over the top-left corner (TopBar.svelte makes room).
if (isMac) document.documentElement.classList.add("mac");

const target = document.getElementById("app") ?? document.body.appendChild(document.createElement("div"));

// A download's own progress window opens this page at "#download/<id>".
const route = /^#download\/([\w-]+)$/.exec(location.hash);
export default route ? mount(DownloadWindow, { target, props: { id: route[1] } }) : mount(App, { target });
