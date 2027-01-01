import * as React from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Fingerprint, KeyRound, ShieldCheck } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/input";
import { ErrorBox } from "@/components/ui/misc";
import { apiUrl, get, resetResume, setCsrfToken } from "@/lib/api";
import { forgetUnsaved } from "@/lib/leave";
import { ensureOwner } from "@/lib/offlineDocs";
import { passkeySignIn, passkeysSupported } from "@/lib/passkey";
import type { Me, User } from "@/lib/types";
import { useAuthConfig } from "./auth";
import { MFAForm, PasswordForm, type LoginResp } from "./LoginPage";

const home = () => new URL(".", document.baseURI).pathname;

/**
 * Sign-in laid over the page when the session ends with something typed on it.
 * The page stays as it was underneath, covered and inert, and nothing is
 * written anywhere: closing the tab loses it. Only the same account gets it
 * back. Anyone else gets a fresh page.
 */
export function SignInAgain({ user, onDone }: { user: User; onDone: () => void }) {
  const cfg = useAuthConfig();
  const qc = useQueryClient();
  const ref = React.useRef<HTMLDialogElement>(null);
  const [mfa, setMfa] = React.useState<{ method: string; challenge: string } | null>(null);
  const [remember, setRemember] = React.useState(false);
  const [error, setError] = React.useState<string | null>(null);

  React.useEffect(() => {
    if (ref.current && !ref.current.open) ref.current.showModal();
  }, []);

  const done = async () => {
    setError(null);
    try {
      const me = await get<Me>("api/auth/me");
      if (me.user.id !== user.id) {
        forgetUnsaved();
        window.location.replace(home());
        return;
      }
      setCsrfToken(me.csrf_token);
      await ensureOwner(me.user.id);
      resetResume();
      qc.setQueryData(["me"], me);
      onDone();
      void qc.invalidateQueries();
    } catch {
      setError("Still signed out. Sign in, then try again.");
    }
  };

  const withPasskey = async () => {
    setError(null);
    try {
      await passkeySignIn(remember);
      await done();
    } catch (e) {
      setError(e instanceof Error ? e.message : "Sign-in failed");
    }
  };

  const discard = () => {
    forgetUnsaved();
    window.location.replace(new URL("login", document.baseURI).pathname);
  };

  const sso = [
    cfg.data?.oidc && { name: cfg.data.oidc.name, path: "api/auth/oidc/login", icon: <KeyRound /> },
    cfg.data?.saml && { name: cfg.data.saml.name, path: "api/auth/saml/login", icon: <ShieldCheck /> },
  ].filter((x) => !!x);

  return (
    <dialog
      ref={ref}
      data-signin
      aria-labelledby="signin-again"
      // Escape must not uncover the page.
      onCancel={(e) => e.preventDefault()}
      onClose={() => ref.current?.showModal()}
      className="m-0 h-dvh max-h-none w-screen max-w-none overflow-y-auto border-0 bg-background p-6 text-foreground backdrop:bg-background"
    >
      <div className="mx-auto grid max-w-sm gap-4">
        <h2 id="signin-again" className="text-2xl font-semibold leading-tight">{mfa ? "Two-factor verification" : "Sign in again"}</h2>
        <p className="text-sm text-muted-foreground">
          You were signed out. What you typed is still here. Sign in as {user.username} and save it.
        </p>
        {error && <ErrorBox error={new Error(error)} />}
        {mfa ? (
          <MFAForm mfa={mfa} onDone={done} onRestart={() => { setMfa(null); setError(null); }} />
        ) : (
          <>
            {cfg.data?.password_login_enabled && (
              <PasswordForm
                username={user.username}
                remember={remember}
                rememberBox={cfg.data.remember_device && (
                  <Checkbox label="Keep me signed in on this device" checked={remember} onChange={(e) => setRemember(e.target.checked)} />
                )}
                onDone={done}
                onMFA={(r: LoginResp) => setMfa({ method: r.mfa_required!, challenge: r.challenge! })}
              />
            )}
            {cfg.data?.passkeys && passkeysSupported() && (
              <Button type="button" variant="outline" onClick={withPasskey}><Fingerprint /> Sign in with a passkey</Button>
            )}
            {sso.map((s) => (
              <Button key={s.path} variant="outline" asChild>
                <a href={apiUrl(s.path)} target="_blank" rel="noopener">{s.icon} {s.name} (new tab)</a>
              </Button>
            ))}
            {sso.length > 0 && <Button type="button" variant="outline" onClick={done}>I signed in in the other tab</Button>}
          </>
        )}
        <Button type="button" variant="ghost" onClick={discard}>Discard it and sign out</Button>
      </div>
    </dialog>
  );
}
