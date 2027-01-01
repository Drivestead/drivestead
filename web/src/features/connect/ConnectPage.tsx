import { PageTitle } from "@/components/ui/page-title";
import * as React from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Navigate, useNavigate, useSearchParams } from "react-router";
import { KeyRound } from "lucide-react";
import { useMe } from "@/features/auth/auth";
import { ApiError, get, post } from "@/lib/api";
import { APP_NAME } from "@/lib/brand";
import { forgetConnect, rememberConnect } from "@/lib/connect";
import { passkeyConsent, passkeysSupported } from "@/lib/passkey";
import { applyAccent } from "@/components/layout/theme";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { ErrorBox, Field, Loading, Notice } from "@/components/ui/misc";

type Consent = {
  app_name: string; redirect_host: string; local: boolean; username: string;
  need_password: boolean; passkey: boolean;
};

/** The permission page an AI app sends the person to. */
export function ConnectPage() {
  const [params] = useSearchParams();
  const id = params.get("request") ?? "";
  const me = useMe();
  const signedIn = !!me.data;
  React.useEffect(() => { if (signedIn) forgetConnect(); }, [signedIn]);

  if (me.isLoading) return <Loading />;
  if (me.error) return <div className="p-6"><ErrorBox error={me.error} /></div>;
  if (!signedIn) {
    rememberConnect(id);
    return <Navigate to="/login" replace />;
  }
  return (
    <main className="mx-auto grid min-h-dvh w-full max-w-md content-center p-4">
      <Permission id={id} />
    </main>
  );
}

function Permission({ id }: { id: string }) {
  const navigate = useNavigate();
  const qc = useQueryClient();
  const q = useQuery({ queryKey: ["consent", id], queryFn: () => get<Consent>(`api/oauth/consent?request=${encodeURIComponent(id)}`), retry: false });
  const [password, setPassword] = React.useState("");
  const [err, setErr] = React.useState<unknown>(null);
  const [busy, setBusy] = React.useState(false);

  const answer = async (allow: boolean, confirm?: () => Promise<void>) => {
    setErr(null); setBusy(true);
    try {
      if (confirm) await confirm();
      const out = await post<{ redirect: string }>("api/oauth/consent", { request: id, allow, password: confirm ? "" : password });
      // The server only allows https and this computer; check anyway.
      if (!/^https?:\/\//i.test(out.redirect)) throw new Error("The app's address isn't valid.");
      window.location.assign(out.redirect);
    } catch (e) {
      setErr(e instanceof ApiError && e.fields?.password ? new Error(e.fields.password) : e);
      setBusy(false);
    }
  };
  const signOut = async () => {
    await post("api/auth/logout");
    rememberConnect(id);
    qc.clear();
    applyAccent(null);
    navigate("/login", { replace: true });
  };

  if (q.isLoading) return <Loading />;
  if (!q.data) {
    return (
      <div className="grid gap-3">
        <ErrorBox error={q.error} />
        <Button variant="outline" className="justify-self-start" onClick={() => navigate("/", { replace: true })}>Go to {APP_NAME}</Button>
      </div>
    );
  }
  const c = q.data;
  return (
    <Card>
      <CardHeader><PageTitle className="text-lg font-semibold leading-tight">Allow this app to read your records?</PageTitle></CardHeader>
      <CardContent className="grid gap-4 text-sm">
        <p className="text-muted-foreground">
          Signed in to {APP_NAME} as <strong className="text-foreground">{c.username}</strong>.{" "}
          <button type="button" className="text-primary underline" onClick={signOut}>Not you?</button>
        </p>
        <div className="grid gap-1 wrap-anywhere">
          <p><strong>{c.app_name}</strong> <span className="text-muted-foreground">(a name the app chose, not verified)</span></p>
          <p className="text-muted-foreground">After you choose, your browser goes to:</p>
          <p className="rounded-md border bg-muted px-3 py-2 font-mono text-base font-semibold">{c.redirect_host}</p>
        </div>
        {c.local && <Notice>This is a program on your own computer. Allow it only if you just started connecting an app there.</Notice>}
        <div>
          <p className="font-medium">It can read</p>
          <ul className="list-disc pl-5 text-muted-foreground">
            <li>Every vehicle you can see</li>
            <li>Fill-ups, service, upgrades, expenses, warranties and costs, with their notes</li>
          </ul>
        </div>
        <div>
          <p className="font-medium">It can&rsquo;t</p>
          <ul className="list-disc pl-5 text-muted-foreground">
            <li>Add, change or delete anything</li>
            <li>See documents, photos, VINs, plates or account settings</li>
          </ul>
        </div>
        <Notice>Allow only if you started this yourself. What the app reads goes to the company that runs it.</Notice>
        {err != null && <ErrorBox error={err} />}
        <form className="grid gap-3" onSubmit={(e) => { e.preventDefault(); void answer(true); }}>
          {c.need_password && (
            <Field label="Your password" htmlFor="c_pw">
              <Input id="c_pw" type="password" autoComplete="current-password" value={password} onChange={(e) => setPassword(e.target.value)} />
            </Field>
          )}
          <div className="flex flex-wrap gap-2">
            <Button type="submit" disabled={busy || (c.need_password && !password)}>Allow</Button>
            {c.passkey && passkeysSupported() && (
              <Button type="button" variant="outline" disabled={busy} onClick={() => void answer(true, () => passkeyConsent(id))}><KeyRound /> Allow with passkey</Button>
            )}
            <Button type="button" variant="ghost" disabled={busy} onClick={() => void answer(false)}>Cancel</Button>
          </div>
        </form>
      </CardContent>
    </Card>
  );
}
