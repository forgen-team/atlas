import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { App } from "./app/App";
import { syncDocumentLang } from "./shared/i18n";
import "./styles/globals.css";

const root = document.getElementById("root");
if (!root) { throw new Error("#root not found"); }

syncDocumentLang();

createRoot(root).render(
  <StrictMode>
    <App />
  </StrictMode>,
);
