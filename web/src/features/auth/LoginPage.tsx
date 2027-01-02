import { PageTitle } from "@/components/ui/page-title";
import { LegalNotice } from "@/components/layout/LegalNotice";
import { Logo } from "@/components/layout/Logo";
import { APP_TAGLINE } from "@/lib/brand";
import * as React from "react";
import { useForm } from "react-hook-form";
import { useQueryClient } from "@tanstack/react-query";
import { Navigate, useNavigate } from "react-router";
import { Fingerprint, KeyRound, LogIn, ShieldCheck } from "lucide-react";
import { apiUrl, applyFieldErrors, post, resetResume } from "@/lib/api";
import { Button } from "@/components/ui/button";
import { Checkbox, Input } from "@/components/ui/input";
import { Card, CardContent, CardDescription, CardHeader } from "@/components/ui/card";
import { ErrorBox, Field, Loading } from "@/components/ui/misc";
import { duration } from "@/lib/format";
import { passkeySignIn, passkeysSupported } from "@/lib/passkey";
import { useAuthConfig, useMe } from "./auth";

export type LoginResp = { user?: unknown; mfa_required?: "totp" | "email" | "recovery"; challenge?: string; email_hint?: string };

function parseFragment(): Record<string, string> {
  const out: Record<string, string> = {};
  new URLSearchParams(window.location.hash.slice(1)).forEach((v, k) => (out[k] = v));
  return out;
}

/** Sign-in and first-run setup: the logo on ink, the form beside it (below it on a phone). */
export function AuthLayout({ children }: { children: React.ReactNode }) {
  return (
    <div className="grid min-h-dvh grid-rows-[auto_1fr] lg:grid-cols-[2fr_3fr] lg:grid-rows-1">
      <div className="dark band flex flex-col justify-end px-6 pb-7 pt-12 lg:justify-center lg:px-14 lg:py-14">
        <div className="mx-auto w-full max-w-sm">
          <Logo className="h-9 lg:h-12" />
          <p className="mt-3 text-lg text-muted-foreground lg:mt-5 lg:text-2xl">{APP_TAGLINE}</p>
        </div>
      </div>
      <main className="flex flex-col px-6 pb-8 pt-4 lg:justify-center lg:py-14">
        <div className="mx-auto w-full max-w-sm">
          {children}
          <LegalNotice className="mt-6" />
        </div>
      </main>
    </div>
  );
}

export function LoginPage() {
  const cfg = useAuthConfig();
  const me = useMe();
  const qc = useQueryClient();
  const navigate = useNavigate();
  const frag = React.useMemo(parseFragment, []);
  const [mfa, setMfa] = React.useState<{ method: string; challenge: string; hint?: string } | null>(
    frag.mfa && frag.challenge ? { method: frag.mfa, challenge: frag.challenge, hint: frag.hint } : null,
  );
  const [error, setError] = React.useState<string | null>(frag.sso_error ?? null);
  const [remember, setRemember] = React.useState(false);
  const [busy, setBusy] = React.useState(false);

  React.useEffect(() => {
    if (window.location.hash) history.replaceState(null, "", window.location.pathname);
  }, []);

  if (cfg.isLoading || me.isLoading) return <Loading />;
  if (me.data) return <Navigate to="/" replace />;
  if (cfg.data?.needs_setup) return <Navigate to="/setup" replace />;

  const rememberBox = cfg.data?.remember_device ? (
    <div className="grid gap-1">
      <Checkbox
        label="Keep me signed in on this device"
        checked={remember}
        onChange={(e) => setRemember(e.target.checked)}
      />
      <p className="pl-8 text-xs text-muted-foreground">
        Only on a device you own. You can revoke it under Settings, Security.
      </p>
    </div>
  ) : null;

  const withPasskey = async () => {
    setError(null); setBusy(true);
    try {
      await passkeySignIn(remember);
      await done();
    } catch (e) {
      setError(e instanceof Error ? e.message : "Sign-in failed");
    } finally {
      setBusy(false);
    }
  };

  const done = async () => {
    resetResume();
    await qc.invalidateQueries({ queryKey: ["me"] });
    navigate("/", { replace: true });
  };

  return (
    <AuthLayout>
      <Card className="border-0">
        <CardHeader>
          <PageTitle className="text-2xl font-semibold leading-tight">{mfa ? "Two-factor verification" : "Sign in"}</PageTitle>
          {mfa && (
            <CardDescription>
              {mfa.method === "totp" && "Enter the 6-digit code from your authenticator app."}
              {mfa.method === "email" && `We emailed a 6-digit code to ${mfa.hint ?? "your address"}.` +
                (cfg.data?.email_code_ttl_seconds ? ` It expires in ${duration(cfg.data.email_code_ttl_seconds)}.` : "")}
              {mfa.method === "recovery" && "Email codes are unavailable. Enter one of your recovery codes."}
            </CardDescription>
          )}
        </CardHeader>
        <CardContent className="grid gap-4">
          {error && <ErrorBox error={new Error(error)} />}
          {mfa ? (
            <MFAForm mfa={mfa} onDone={done} onRestart={() => { setMfa(null); setError(null); }} />
          ) : (
            <>
              {cfg.data?.password_login_enabled && (
                <PasswordForm
                  remember={remember}
                  rememberBox={rememberBox}
                  onDone={done}
                  onMFA={(r) => setMfa({ method: r.mfa_required!, challenge: r.challenge!, hint: r.email_hint })}
                />
              )}
              {cfg.data?.passkeys && passkeysSupported() && (
                <Button type="button" variant="outline" disabled={busy} onClick={withPasskey}><Fingerprint /> Sign in with a passkey</Button>
              )}
              {(cfg.data?.oidc || cfg.data?.saml) && (
                <div className="grid gap-2">
                  {!cfg.data?.password_login_enabled && rememberBox}
                  {cfg.data?.password_login_enabled && <div className="text-center text-xs text-muted-foreground">or</div>}
                  {cfg.data.oidc && (
                    <Button variant="outline" asChild>
                      <a href={apiUrl(remember ? "api/auth/oidc/login?remember=1" : "api/auth/oidc/login")}><KeyRound /> {cfg.data.oidc.name}</a>
                    </Button>
                  )}
                  {cfg.data.saml && (
                    <Button variant="outline" asChild>
                      <a href={apiUrl(remember ? "api/auth/saml/login?remember=1" : "api/auth/saml/login")}><ShieldCheck /> {cfg.data.saml.name}</a>
                    </Button>
                  )}
                </div>
              )}
            </>
          )}
        </CardContent>
      </Card>
      <p className="mt-2 text-sm text-muted-foreground">Accounts are created by your administrator.</p>
    </AuthLayout>
  );
}

export function PasswordForm({ remember, rememberBox, onDone, onMFA, username }: {
  username?: string;
  remember: boolean;
  rememberBox: React.ReactNode;
  onDone: () => void;
  onMFA: (r: LoginResp) => void;
}) {
  const { register, handleSubmit, formState } = useForm<{ username: string; password: string }>({ defaultValues: { username, password: "" } });
  const [err, setErr] = React.useState<string | null>(null);
  const submit = handleSubmit(async (v) => {
    setErr(null);
    try {
      const r = await post<LoginResp>("api/auth/login", { ...v, remember });
      if (r.mfa_required) onMFA(r);
      else onDone();
    } catch (e) {
      setErr(e instanceof Error ? e.message : "Sign-in failed");
    }
  });
  return (
    <form onSubmit={submit} className="grid gap-4" noValidate>
      {err && <ErrorBox error={new Error(err)} />}
      <Field label="Username" htmlFor="username" error={formState.errors.username?.message}>
        <Input id="username" autoComplete="username" autoCapitalize="none" autoFocus={!username} {...register("username", { required: "Enter your username" })} />
      </Field>
      <Field label="Password" htmlFor="password" error={formState.errors.password?.message}>
        <Input id="password" type="password" autoComplete="current-password" autoFocus={!!username} {...register("password", { required: "Enter your password" })} />
      </Field>
      {rememberBox}
      <Button type="submit" size="lg" disabled={formState.isSubmitting}><LogIn /> Sign in</Button>
    </form>
  );
}

export function MFAForm({ mfa, onDone, onRestart }: { mfa: { method: string; challenge: string }; onDone: () => void; onRestart: () => void }) {
  const [useRecovery, setUseRecovery] = React.useState(mfa.method === "recovery");
  const { register, handleSubmit, setError, formState } = useForm<{ code: string }>();
  const [err, setErr] = React.useState<string | null>(null);
  const submit = handleSubmit(async ({ code }) => {
    setErr(null);
    try {
      await post("api/auth/login/mfa", useRecovery
        ? { challenge: mfa.challenge, recovery_code: code }
        : { challenge: mfa.challenge, code: code.replace(/\s/g, "") });
      onDone();
    } catch (e) {
      const m = applyFieldErrors(e, setError);
      if (m) setErr(m);
    }
  });
  return (
    <form onSubmit={submit} className="grid gap-4" noValidate>
      {err && <ErrorBox error={new Error(err)} />}
      <Field label={useRecovery ? "Recovery code" : "Code"} htmlFor="code" error={formState.errors.code?.message}>
        <Input
          id="code"
          autoFocus
          autoComplete="one-time-code"
          inputMode={useRecovery ? "text" : "numeric"}
          pattern={useRecovery ? undefined : "[0-9 ]*"}
          maxLength={useRecovery ? 24 : 7}
          {...register("code", { required: "Enter the code" })}
        />
      </Field>
      <Button type="submit" size="lg" disabled={formState.isSubmitting}>Verify</Button>
      <div className="flex justify-between text-sm">
        {mfa.method !== "recovery" && (
          <button type="button" className="text-primary underline underline-offset-4" onClick={() => setUseRecovery(!useRecovery)}>
            {useRecovery ? "Use my 6-digit code instead" : "Use a recovery code"}
          </button>
        )}
        <button type="button" className="text-muted-foreground hover:underline" onClick={onRestart}>Start over</button>
      </div>
    </form>
  );
}
