package app

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/Drivestead/drivestead/internal/auth"
	"github.com/Drivestead/drivestead/internal/brand"
	"github.com/Drivestead/drivestead/internal/db/store"
	"github.com/Drivestead/drivestead/internal/httpx"
)

// lockNoticeEvery is the least time between two lockout emails of one kind to
// one account, so a flood of wrong passwords can't become a flood of email.
const lockNoticeEvery = 6 * time.Hour

// securityMailTimeout bounds one security email.
const securityMailTimeout = 20 * time.Second

// securityEmail sends an account-security notice when email is set up and the
// address is verified. It returns at once and sends in the background: a slow
// or failing mail server must not hold up a sign-in or a password change, and
// the time a sign-in takes must not show whether the account exists. Failures
// are logged, never shown to the caller.
func (s *Server) securityEmail(ctx context.Context, u store.User, subject, body string) {
	if u.Email == nil || u.EmailVerifiedAt == nil {
		return
	}
	ctx = context.WithoutCancel(ctx)
	s.securityMail.Go(func() {
		ctx, cancel := context.WithTimeout(ctx, securityMailTimeout)
		defer cancel()
		if !s.emailConfigured(ctx) {
			return
		}
		if err := s.sendMail(ctx, *u.Email, subject, body); err != nil {
			s.log.Warn("security email", "user_id", u.ID, "err", err)
		}
	})
}

// WaitSecurityMail waits for security emails still being sent, or for ctx.
func (s *Server) WaitSecurityMail(ctx context.Context) {
	done := make(chan struct{})
	go func() {
		s.securityMail.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
	}
}

// requestOrigin describes where a request came from, for a security email.
func (s *Server) requestOrigin(r *http.Request) string {
	return fmt.Sprintf("Device: %s\nIP address: %s\nTime: %s\n",
		deviceNameFromUA(r.UserAgent()), httpx.ClientIP(r), s.now().UTC().Format(time.RFC1123))
}

// lockNotice emails the account's owner about a lockout, at most once every
// lockNoticeEvery for each kind. The kinds are counted apart, so wrong
// passwords, which anyone can send, can't hide the more serious ones.
func (s *Server) lockNotice(r *http.Request, u store.User, kind, subject, body string) {
	if u.DisabledAt != nil {
		return
	}
	if ok, _, _ := s.lockNotices.Take(fmt.Sprintf("%s|%d", kind, u.ID)); !ok {
		return
	}
	s.securityEmail(r.Context(), u, subject, body+"\n\n"+s.requestOrigin(r)+
		fmt.Sprintf("\nIf it keeps happening, the next email like this comes after %d hours at the earliest.\n", int(lockNoticeEvery.Hours())))
}

// passwordLockNotice reports wrong passwords at sign-in. everywhere means they
// came from many networks.
func (s *Server) passwordLockNotice(r *http.Request, u store.User, everywhere bool) {
	if u.PasswordHash == auth.NoPassword {
		return // nothing to guess
	}
	what := "Someone entered a wrong password for your " + brand.Name + " account too many times. Sign-in with a password is blocked for 15 minutes from that network. Other networks are not affected."
	if everywhere {
		what = "Someone entered wrong passwords for your " + brand.Name + " account from many places. For 15 minutes, sign-in with a password only works from networks you have signed in from in the last 90 days."
	}
	s.lockNotice(r, u, "password", "Too many wrong passwords for your "+brand.Name+" account", what+
		"\n\nIf this was you, wait and try again. If not, none of those tries got in, and there is nothing you need to do. If you use the same password anywhere else, change it under Settings > Security.")
}

// secondFactorLockNotice reports wrong codes after a correct first step.
func (s *Server) secondFactorLockNotice(r *http.Request, u store.User) {
	s.lockNotice(r, u, "second factor", "Too many wrong codes for your "+brand.Name+" account",
		"Someone passed the first step of signing in to your "+brand.Name+" account, then entered too many wrong two-factor codes. They did not get in. Entering codes is blocked for 15 minutes.\n\n"+
			"If this was not you, someone else can pass the first step. Change your password now under Settings > Security, and also the one at your sign-in provider if you use single sign-on.")
}

// confirmLockNotice reports wrong passwords typed inside a signed-in session.
func (s *Server) confirmLockNotice(r *http.Request, u store.User) {
	s.lockNotice(r, u, "confirm", "Too many wrong passwords in your "+brand.Name+" account",
		"Someone who is signed in to your "+brand.Name+" account entered a wrong password too many times while confirming a change. The change was not made, and confirming with a password is blocked for 15 minutes.\n\n"+
			"If this was not you, someone is using a browser where you are signed in. Change your password under Settings > Security, which signs out every other device.")
}

const notYou = "\nIf this was not you, change your password under Settings > Security right away. If you can't sign in, contact your administrator.\n"

// passwordChangedNotice tells the owner about a new password. by names the
// administrator who set it, and is empty when it was the owner.
func (s *Server) passwordChangedNotice(r *http.Request, u store.User, by string) {
	what := "The password of your " + brand.Name + " account was changed."
	end := notYou
	if by != "" {
		what = "The administrator " + by + " set a new password for your " + brand.Name + " account and removed your passkeys."
		end = "\nIf you did not expect this, ask your administrator.\n"
	}
	s.securityEmail(r.Context(), u, "Your "+brand.Name+" password was changed", what+"\n\n"+s.requestOrigin(r)+end)
}

// twoFactorNotice tells the owner that two-factor sign-in changed.
func (s *Server) twoFactorNotice(r *http.Request, u store.User, what string) {
	s.securityEmail(r.Context(), u, "Two-factor sign-in changed on your "+brand.Name+" account", what+"\n\n"+s.requestOrigin(r)+notYou)
}

// addressChangedNotice goes to the old address. Without it, whoever takes over
// an account could change the address first and none of the other notices would
// reach the owner. u is the account as it was before the change.
func (s *Server) addressChangedNotice(r *http.Request, u store.User) {
	s.securityEmail(r.Context(), u, "The email address of your "+brand.Name+" account was changed",
		"This address was removed from your "+brand.Name+" account or replaced by another one. Emails about the account no longer come here.\n\n"+s.requestOrigin(r)+notYou)
}

// CommandLineNotice tells the owner about a change made with the command line
// tool, and waits until the email is sent or has failed.
func (s *Server) CommandLineNotice(ctx context.Context, u store.User, subject, what string) {
	s.securityEmail(ctx, u, subject, what+"\n\nTime: "+s.now().UTC().Format(time.RFC1123)+
		"\n\nIf you did not expect this, ask your administrator.\n")
	s.WaitSecurityMail(ctx)
}
