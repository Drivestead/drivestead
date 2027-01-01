import { loadError } from "@/lib/loadError";
import { useQuery } from "@tanstack/react-query";
import { CheckCircle2, ListTree, Network, RefreshCw, TriangleAlert } from "lucide-react";
import { get } from "@/lib/api";
import { Button } from "@/components/ui/button";
import { TitledBox } from "@/components/ui/titled-box";
import { Badge, ErrorBox, Loading, Notice } from "@/components/ui/misc";

type ProxyCheckResult = {
  peer_ip: string;
  peer_trusted: boolean;
  client_ip: string;
  client_ip_source: "peer" | "x-forwarded-for" | "cf-connecting-ip" | "x-real-ip";
  client_ip_header: string;
  trusted_proxies: string[];
  base_url: string;
  headers: Record<string, string[]>;
  warnings: { code: string; message: string }[];
};

const sourceLabel: Record<ProxyCheckResult["client_ip_source"], string> = {
  peer: "direct connection (no trusted forwarding header)",
  "x-forwarded-for": "X-Forwarded-For",
  "cf-connecting-ip": "CF-Connecting-IP",
  "x-real-ip": "X-Real-IP",
};

/** Shows how the app sees the admin's own request through the reverse proxy. */
export function ProxyTab() {
  const q = useQuery({
    queryKey: ["admin", "proxy-check"],
    queryFn: () => get<ProxyCheckResult>("api/admin/proxy-check"),
    staleTime: 0,
  });
  if (q.isLoading) return <Loading />;
  if (loadError(q)) return <ErrorBox error={loadError(q)} />;
  const r = q.data!;
  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-4">
      <TitledBox title="Proxy check" hint="How your own request reaches the app" icon={Network} aside={
          <Button variant="outline" size="sm" onClick={() => q.refetch()} disabled={q.isFetching}>
            <RefreshCw className={q.isFetching ? "size-4 animate-spin" : "size-4"} /> Check again
          </Button>
        }>
        <div className="grid gap-4 text-sm">
          <p className="text-muted-foreground">
            This is what the app sees for your own request. Your IP below should match your public IP. If it shows your
            proxy's address instead, follow the warning or the guide for your proxy in <span className="font-mono">docs/REVERSE-PROXY.md</span>.
          </p>
          {r.warnings.length === 0 ? (
            <div className="flex items-center gap-2 text-success">
              <CheckCircle2 className="size-5" /> No problems found.
            </div>
          ) : (
            <ul className="grid gap-2">
              {r.warnings.map((w) => (
                <li key={w.code} className="flex gap-2 rounded-md border border-warning/50 bg-warning/10 p-3">
                  <TriangleAlert className="mt-0.5 size-4 shrink-0" />
                  <span className="min-w-0 wrap-anywhere">{w.message}</span>
                </li>
              ))}
            </ul>
          )}
          <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-2">
            <dt className="text-muted-foreground">Your IP</dt>
            <dd className="font-mono">{r.client_ip || "unknown"}</dd>
            <dt className="text-muted-foreground">Taken from</dt>
            <dd>{sourceLabel[r.client_ip_source] ?? r.client_ip_source}</dd>
            <dt className="text-muted-foreground">Connected from</dt>
            <dd className="flex flex-wrap items-center gap-2">
              <span className="font-mono">{r.peer_ip || "unknown"}</span>
              <Badge variant={r.peer_trusted ? "success" : "secondary"}>{r.peer_trusted ? "trusted proxy" : "not trusted"}</Badge>
            </dd>
            <dt className="text-muted-foreground">Client IP header</dt>
            <dd className="font-mono">{r.client_ip_header}</dd>
            <dt className="text-muted-foreground">Trusted proxies</dt>
            <dd className="font-mono break-all">{r.trusted_proxies.length ? r.trusted_proxies.join(", ") : "none"}</dd>
            <dt className="text-muted-foreground">Base URL</dt>
            <dd className="font-mono break-all">{r.base_url}</dd>
          </dl>
        </div>
      </TitledBox>
      <TitledBox title="Forwarding headers received" hint="What your proxy sent along with this request" icon={ListTree}>
        <div className="text-sm">
          {Object.keys(r.headers).length === 0 ? (
            <Notice>No forwarding headers arrived with this request.</Notice>
          ) : (
            <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-2">
              {Object.entries(r.headers).map(([k, vs]) => (
                <div key={k} className="contents">
                  <dt className="font-mono text-muted-foreground">{k}</dt>
                  <dd className="font-mono break-all">{vs.join(" | ")}</dd>
                </div>
              ))}
            </dl>
          )}
          <p className="mt-3 text-xs text-muted-foreground">
            The app reads only the client IP header above, and only from trusted proxies. It never uses
            X-Forwarded-Proto or X-Forwarded-Host: every link and redirect is built from the base URL.
          </p>
        </div>
      </TitledBox>
    </div>
  );
}
