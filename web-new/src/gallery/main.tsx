import "@/styles.css";
import "./fonts";
import "./gallery.css";

import { createRoot } from "react-dom/client";

import { Harness, applyEnvironment } from "./harness";
import { IndexPage } from "./index-page";
import { readParams } from "./params";

const params = readParams();
applyEnvironment(params);

const el = document.getElementById("root");
if (el) {
  createRoot(el).render(
    params.c && params.s ? <Harness params={params} /> : <IndexPage />,
  );
}
