import { createRoot } from "react-dom/client";
import { App } from "./App";
import { analyze } from "./analyze";
import "./styles.css";

createRoot(document.getElementById("root")!).render(<App analyze={analyze} />);
