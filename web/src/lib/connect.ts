// An app's sign-in request has to survive the person signing in first, which
// may leave the page (single sign-on). Kept for this tab only.
const KEY = "drivestead-connect";

export const rememberConnect = (id: string) => sessionStorage.setItem(KEY, id);
export const pendingConnect = () => sessionStorage.getItem(KEY);
export const forgetConnect = () => sessionStorage.removeItem(KEY);
export const connectPath = (id: string) => `/connect?request=${encodeURIComponent(id)}`;
