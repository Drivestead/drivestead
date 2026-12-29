import * as React from "react";
import { Fingerprint, ShieldCheck } from "lucide-react";
import { ApiError, get, post, setStepUpHandler } from "@/lib/api";
import { passkeyStepUp, passkeysSupported } from "@/lib/passkey";
import { useUser } from "@/features/auth/auth";
import { Button } from "@/components/ui/button";
import { Dialog } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { ErrorBox, Field, Notice } from "@/components/ui/misc";

/**
 * Password prompt for admin step-up. While mounted, any admin request the
 * server refuses with "step_up_required" opens this dialog; after a correct
 * password the request is retried automatically.
 */
export function StepUpProvider({ children }: { children: React.ReactNode }) {
  const me = useUser();
  const [open, setOpen] = React.useState(false);
  const [password, setPassword] = React.useState("");
  const [err, setErr] = React.useState<string | null>(null);
  const [busy, setBusy] = React.useState(false);
  const [hasPasskey, setHasPasskey] = React.useState(false);
  const pending = React.useRef<((ok: boolean) => void) | null>(null);
  const inflight = React.useRef<Promise<boolean> | null>(null);

  React.useEffect(() => {
    setStepUpHandler(() => {
      // Several refused requests at once share one prompt.
      if (!inflight.current) {
        inflight.current = new Promise<boolean>((resolve) => {
          pending.current = resolve;
          setPassword(""); setErr(null); setHasPasskey(false); setOpen(true);
          void get<{ passkey: boolean }>("api/admin/step-up").then((s) => setHasPasskey(s.passkey)).catch(() => { /* password still works */ });
        }).finally(() => { inflight.current = null; });
      }
      return inflight.current;
    });
    return () => setStepUpHandler(null);
  }, []);

  const finish = (ok: boolean) => {
    setOpen(false); setPassword("");
    pending.current?.(ok);
    pending.current = null;
  };

  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    setBusy(true); setErr(null);
    try {
      await post("api/admin/step-up", { password });
      finish(true);
    } catch (ex) {
      setErr(ex instanceof ApiError ? (ex.fields.password ?? ex.message) : "Something went wrong");
    } finally {
      setBusy(false);
    }
  };

  const usePasskey = async () => {
    setBusy(true); setErr(null);
    try {
      await passkeyStepUp();
      finish(true);
    } catch (ex) {
      setErr(ex instanceof Error ? ex.message : "Something went wrong");
    } finally {
      setBusy(false);
    }
  };

  return (
    <>
      {children}
      <Dialog open={open} onClose={() => finish(false)} title="Confirm it's you" guard={false}>
        <form onSubmit={submit} className="grid gap-3" noValidate>
          <p className="flex items-start gap-2 text-sm text-muted-foreground">
            <ShieldCheck className="mt-0.5 size-4 shrink-0" />
            This action affects other users or every stored secret. You won't be asked again for 5 minutes.
          </p>
          {err && <ErrorBox error={new Error(err)} />}
          {me.has_password ? (
            <Field label="Your password" htmlFor="stepup_pw">
              <Input id="stepup_pw" type="password" autoComplete="current-password" autoFocus
                value={password} onChange={(e) => setPassword(e.target.value)} />
            </Field>
          ) : (
            <Notice>Your account signs in with single sign-on. If you signed in more than 10 minutes ago, sign out and back in first.</Notice>
          )}
          <div className="flex flex-wrap justify-end gap-2">
            {hasPasskey && passkeysSupported() && (
              <Button type="button" variant="outline" className="mr-auto" disabled={busy} onClick={usePasskey}><Fingerprint /> Use a passkey</Button>
            )}
            <Button type="button" variant="outline" onClick={() => finish(false)}>Cancel</Button>
            <Button type="submit" disabled={busy || (me.has_password && !password)}>Continue</Button>
          </div>
        </form>
      </Dialog>
    </>
  );
}
