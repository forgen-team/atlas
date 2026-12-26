import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { App } from "./app/App";
import { syncDocumentLang } from "./shared/i18n";
// Fonts: IBM Plex Sans KR / Mono (forgen identity), bundled with the build — no external requests.
import "@fontsource/ibm-plex-sans-kr/400.css";
import "@fontsource/ibm-plex-sans-kr/500.css";
import "@fontsource/ibm-plex-sans-kr/600.css";
import "@fontsource/ibm-plex-mono/400.css";
import "./styles/globals.css";

const root = document.getElementById("root");
if (!root) { throw new Error("#root not found"); }

syncDocumentLang();

createRoot(root).render(
  <StrictMode>
    <App />
  </StrictMode>,
);
