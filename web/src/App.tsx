import { useEffect, useState } from "react";
import type { Filters, Meta } from "./api";
import { emptyFilters, url, useApi } from "./api";
import { Alerts } from "./Alerts";
import { Compare } from "./Compare";
import { Consumption } from "./Consumption";
import { Context } from "./Context";
import { Export } from "./Export";
import { FilterBar } from "./FilterBar";
import { Overview } from "./Overview";
import { SessionDetail } from "./SessionDetail";
import { Sessions } from "./Sessions";
import { TaskDetail, Tasks } from "./Tasks";
import { Status } from "./ui";

const POLL_MS = 30_000;

const views = [
  ["", "visão geral"],
  ["sessions", "sessões"],
  ["tasks", "fichas"],
  ["compare", "comparações"],
  ["alerts", "alertas"],
  ["consumption", "consumo"],
  ["context", "contexto"],
  ["export", "exportar"],
];

function useRoute(): string[] {
  const read = () => window.location.hash.replace(/^#\/?/, "").split("/").map((part) => {
    try {
      return decodeURIComponent(part);
    } catch {
      return part;
    }
  });
  const [route, setRoute] = useState(read);
  useEffect(() => {
    const change = () => setRoute(read());
    window.addEventListener("hashchange", change);
    return () => window.removeEventListener("hashchange", change);
  }, []);
  return route;
}

// useDataVersion polls a cheap counter and bumps when the database changed.
function useDataVersion(): number {
  const [version, setVersion] = useState({ seen: undefined as number | undefined, reload: 0 });
  useEffect(() => {
    const check = () => {
      if (document.hidden) return;
      fetch("/api/version")
        .then((r) => (r.ok ? r.json() : Promise.reject()))
        .then((v: { data_version: number }) =>
          setVersion((s) =>
            s.seen === v.data_version ? s : { seen: v.data_version, reload: s.reload + (s.seen === undefined ? 0 : 1) },
          ),
        )
        .catch(() => undefined); // The views report an unreachable server.
    };
    check();
    const timer = window.setInterval(check, POLL_MS);
    return () => window.clearInterval(timer);
  }, []);
  return version.reload;
}

interface ViewProps {
  view: string;
  id?: string;
  filters: Filters;
  reload: number;
  forensicAllowed: boolean;
}

function View({ view, id, filters, reload, forensicAllowed }: ViewProps) {
  const props = { filters, reload };
  switch (view) {
    case "sessions":
      return id ? <SessionDetail id={id} {...props} /> : <Sessions {...props} />;
    case "tasks":
      return id ? <TaskDetail id={id} {...props} /> : <Tasks {...props} />;
    case "compare":
      return <Compare {...props} />;
    case "alerts":
      return <Alerts {...props} />;
    case "consumption":
      return <Consumption {...props} />;
    case "context":
      return <Context {...props} />;
    case "export":
      return <Export filters={filters} forensicAllowed={forensicAllowed} />;
    default:
      return <Overview {...props} />;
  }
}

export function App() {
  const [view = "", id] = useRoute();
  const [filters, setFilters] = useState<Filters>(emptyFilters);
  const reload = useDataVersion();
  const meta = useApi<Meta>(url("/api/meta", { ...emptyFilters, period: "", project: filters.project }), reload);
  return (
    <>
      <header>
        <h1>AgentOps</h1>
        <nav aria-label="seções">
          {views.map(([id, label]) => (
            <a key={id} href={`#/${id}`} aria-current={view === id ? "page" : undefined}>{label}</a>
          ))}
        </nav>
      </header>
      <main>
        <Status state={meta}>
          {(m) => (
            <>
              <FilterBar
                meta={m}
                filters={filters}
                // Models, agents and accounts belong to one project.
                onChange={(f) => setFilters(f.project === filters.project ? f : { ...emptyFilters, project: f.project })}
              />
              <View
                view={view}
                id={id}
                filters={filters}
                reload={reload}
                forensicAllowed={m.projects.find((p) => p.slug === m.project)?.content_policy === "content"}
              />
            </>
          )}
        </Status>
      </main>
    </>
  );
}
