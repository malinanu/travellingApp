import type { Access, FieldAccess } from 'payload';

// Shared access rules (security audit H8). Before these, every collection
// used Payload's default for writes (any signed-in user), so an editor could
// create admins or change other users' passwords, and anyone could list the
// CMS accounts.

type WithRole = { role?: string } | null | undefined;

export const isAdmin: Access = ({ req }) => (req.user as WithRole)?.role === 'admin';

export const isAdminField: FieldAccess = ({ req }) => (req.user as WithRole)?.role === 'admin';

export const isSignedIn: Access = ({ req }) => Boolean(req.user);

/** Admins see every user; anyone else signed in sees only themselves. */
export const adminOrSelf: Access = ({ req }) => {
  const user = req.user as (WithRole & { id?: string | number }) | null;
  if (!user) return false;
  if (user.role === 'admin') return true;
  return { id: { equals: user.id } };
};

/** Signed-in staff see drafts; the public only sees published items. */
export const publishedOrSignedIn: Access = ({ req }) => {
  if (req.user) return true;
  return { status: { equals: 'published' } };
};
