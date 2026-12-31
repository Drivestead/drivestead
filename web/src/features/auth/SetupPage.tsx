import { PageTitle } from "@/components/ui/page-title";
import * as React from "react";
import { useForm } from "react-hook-form";
import { zodResolver } from "@hookform/resolvers/zod";
import { z } from "zod";
import { Navigate, useNavigate } from "react-router";
import { useQueryClient } from "@tanstack/react-query";
import { applyFieldErrors, post } from "@/lib/api";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Card, CardContent, CardDescription, CardHeader } from "@/components/ui/card";
import { ErrorBox, Field, Loading } from "@/components/ui/misc";
import { useAuthConfig } from "./auth";
import { AuthLayout } from "./LoginPage";

const schema = z
  .object({
    token: z.string().min(10, "Paste the setup token from the container log"),
    username: z.string().regex(/^[A-Za-z0-9][A-Za-z0-9._@-]{2,63}$/, "3-64 characters: letters, digits, . _ @ -"),
    email: z.union([z.literal(""), z.email("Enter a valid email")]),
    password: z.string().min(15, "At least 15 characters"),
    confirm: z.string(),
  })
  .refine((v) => v.password === v.confirm, { path: ["confirm"], message: "Passwords don't match" });
type Values = z.infer<typeof schema>;

export function SetupPage() {
  const cfg = useAuthConfig();
  const qc = useQueryClient();
  const navigate = useNavigate();
  const [err, setErr] = React.useState<string | null>(null);
  const { register, handleSubmit, setError, formState } = useForm<Values>({ resolver: zodResolver(schema), defaultValues: { email: "" } });

  if (cfg.isLoading) return <Loading />;
  if (!cfg.data?.needs_setup) return <Navigate to="/login" replace />;

  const submit = handleSubmit(async ({ confirm: _c, ...v }) => {
    void _c;
    setErr(null);
    try {
      await post("api/auth/setup", v);
      await qc.invalidateQueries();
      navigate("/", { replace: true });
    } catch (e) {
      const m = applyFieldErrors(e, setError);
      if (m) setErr(m);
    }
  });
  const e = formState.errors;
  return (
    <AuthLayout>
      <Card className="border-0">
        <CardHeader>
          <PageTitle className="text-2xl font-semibold leading-tight">Create the admin account</PageTitle>
          <CardDescription>
            This is a new installation. The setup token is printed once in the container log
            (<code className="text-xs">docker logs vet</code>, line “FIRST-RUN SETUP”).
          </CardDescription>
        </CardHeader>
        <CardContent>
          <form onSubmit={submit} className="grid gap-4" noValidate>
            {err && <ErrorBox error={new Error(err)} />}
            <Field label="Setup token" htmlFor="token" error={e.token?.message}>
              <Input id="token" autoComplete="off" autoCapitalize="none" spellCheck={false} {...register("token")} />
            </Field>
            <Field label="Username" htmlFor="username" error={e.username?.message}>
              <Input id="username" autoComplete="username" autoCapitalize="none" {...register("username")} />
            </Field>
            <Field label="Email (optional)" htmlFor="email" error={e.email?.message} hint="Used for email codes and service reminders.">
              <Input id="email" type="email" autoComplete="email" {...register("email")} />
            </Field>
            <Field label="Password" htmlFor="password" error={e.password?.message} hint="15+ characters. A passphrase of a few words works well.">
              <Input id="password" type="password" autoComplete="new-password" {...register("password")} />
            </Field>
            <Field label="Confirm password" htmlFor="confirm" error={e.confirm?.message}>
              <Input id="confirm" type="password" autoComplete="new-password" {...register("confirm")} />
            </Field>
            <Button type="submit" size="lg" disabled={formState.isSubmitting}>Create admin account</Button>
          </form>
        </CardContent>
      </Card>
    </AuthLayout>
  );
}
