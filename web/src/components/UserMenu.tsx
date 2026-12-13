import { useEffect, useRef, useState } from "react";
import type { GetMeResponse } from "../gen/prova/v1/access_pb";

function roleLabel(role: string): string {
  return role === "owner" ? "Admin" : role === "member" ? "Member" : "";
}

function Tick() {
  return (
    <svg width="14" height="14" viewBox="0 0 14 14" aria-label="Current team">
      <path d="M3 7.5 6 10.5 11 4" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round" />
    </svg>
  );
}

/**
 * The menu under the person's name at the top right (ADR 0033): who they are, their role in
 * this team ("Admin · Acme", with Add users beside it for admins), the teams they can switch
 * to and a distribution's links (Create a team, Prova codes, …), then Sign out.
 */
export function UserMenu({ me, onSignOut }: { me: GetMeResponse; onSignOut?: () => void }) {
  const [open, setOpen] = useState(false);
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (!open) return;
    const close = (e: MouseEvent | KeyboardEvent) => {
      if (e instanceof KeyboardEvent ? e.key === "Escape" : !ref.current?.contains(e.target as Node)) setOpen(false);
    };
    document.addEventListener("mousedown", close);
    document.addEventListener("keydown", close);
    return () => {
      document.removeEventListener("mousedown", close);
      document.removeEventListener("keydown", close);
    };
  }, [open]);

  const name = me.displayName || me.email;
  const menu = me.accountMenu;
  const teams = menu?.teams ?? [];
  const role = roleLabel(me.role);
  return (
    <div className="user-menu" ref={ref}>
      <button className="user-button" aria-haspopup="menu" aria-expanded={open} onClick={() => setOpen(!open)}>
        <span className="avatar" aria-hidden>
          {(name.trim()[0] ?? "?").toUpperCase()}
        </span>
        <span className="user-name">{name}</span>
        <svg width="12" height="12" viewBox="0 0 12 12" aria-hidden>
          <path d="M3 4.5 6 7.5 9 4.5" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" />
        </svg>
      </button>
      {open && (
        <div className="user-pop" role="menu">
          <div className="user-pop-head">
            <strong>{name}</strong>
            {me.displayName && me.email && <div className="muted small">{me.email}</div>}
            {me.teamName && (
              <div className="small user-role">
                <span>
                  {role && <span className="badge">{role}</span>} {me.teamName}
                </span>
                {me.role === "owner" && me.scopes.includes("admin") && (
                  <a role="menuitem" className="user-role-add" href="/settings#people">
                    Add users
                  </a>
                )}
              </div>
            )}
          </div>
          {teams.length > 1 && (
            <>
              <hr />
              <div className="user-pop-label">Switch team</div>
              {teams.map((t) => (
                <a key={t.url} role="menuitem" href={t.url} className={t.current ? "current" : ""} aria-current={t.current || undefined}>
                  <span>{t.name}</span>
                  {t.current ? <Tick /> : <span className="muted small">{roleLabel(t.role)}</span>}
                </a>
              ))}
            </>
          )}
          {menu && menu.links.length > 0 && <hr />}
          {menu?.links.map((l) => (
            <a key={l.url} role="menuitem" href={l.url}>
              {l.label}
            </a>
          ))}
          {onSignOut && (
            <>
              <hr />
              <button role="menuitem" className="link" onClick={onSignOut}>
                Sign out
              </button>
            </>
          )}
        </div>
      )}
    </div>
  );
}
