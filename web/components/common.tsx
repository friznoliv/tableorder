"use client";

import { FormEvent, ReactNode, useEffect, useRef, useState } from "react";
import { CircleAlert, LogOut, UtensilsCrossed, X } from "lucide-react";
import { api, currentUser, message } from "../lib/api";
import { Role, User } from "../lib/model";

export function Logo() {
  return <a className="brand" href="/" aria-label="TableOrder, главная"><span><UtensilsCrossed size={19} aria-hidden /></span>TableOrder<span className="brand-dot">.</span></a>;
}

export function useUser() {
  const [user, setUser] = useState<User | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  useEffect(() => {
    let active = true;
    currentUser().then((value) => { if (active) setUser(value); })
      .catch((failure) => { if (active) setError(message(failure)); })
      .finally(() => { if (active) setLoading(false); });
    return () => { active = false; };
  }, []);
  return { user, setUser, loading, error };
}

export function ErrorMessage({ children }: { children: ReactNode }) {
  return children ? <p className="feedback error" role="alert"><CircleAlert size={18} aria-hidden />{children}</p> : null;
}

export function AuthForm({ onSuccess, registration = true }: { onSuccess: (user: User) => void; registration?: boolean }) {
  const [register, setRegister] = useState(false);
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const fields = new FormData(event.currentTarget);
    const data = Object.fromEntries(fields.entries());
    setError("");
    setPending(true);
    try {
      onSuccess(await api<User>("auth/" + (register ? "register" : "login"), "POST", data));
    } catch (failure) {
      setError(message(failure));
    } finally {
      setPending(false);
    }
  }

  return <div className="auth-form">
    <h2>{register ? "Создать аккаунт" : "Войти в аккаунт"}</h2>
    <form className="stack" onSubmit={submit}>
      {register && <label>Имя<input name="name" autoComplete="name" required minLength={2} maxLength={70} /></label>}
      <label>Email<input type="email" name="email" autoComplete="email" required /></label>
      <label>Пароль<input type="password" name="password" autoComplete={register ? "new-password" : "current-password"}
        required minLength={register ? 8 : undefined} maxLength={72} /></label>
      <ErrorMessage>{error}</ErrorMessage>
      <button className="button primary" disabled={pending}>{pending ? "Подождите…" : register ? "Зарегистрироваться" : "Войти"}</button>
    </form>
    {registration && <button className="text-button" onClick={() => { setError(""); setRegister(!register); }}>
      {register ? "Уже есть аккаунт" : "Создать аккаунт"}
    </button>}
  </div>;
}

export function Modal({ title, children, close }: { title: string; children: ReactNode; close: () => void }) {
  const dialog = useRef<HTMLDialogElement>(null);
  useEffect(() => {
    const element = dialog.current;
    element?.showModal();
    return () => { element?.close(); };
  }, []);
  return <dialog ref={dialog} onCancel={(event) => { event.preventDefault(); close(); }} aria-label={title}>
    <div className="dialog-content">
      <button className="icon-button dialog-close" title="Закрыть" aria-label="Закрыть" onClick={close}><X size={21} /></button>
      {children}
    </div>
  </dialog>;
}

export function StaffFrame({ title, roles, children }: { title: string; roles: Role[]; children: (user: User) => ReactNode }) {
  const { user, setUser, loading, error } = useUser();
  const [logoutError, setLogoutError] = useState("");
  async function signOut() {
    try {
      await api("auth/logout", "POST");
      setUser(null);
    } catch (failure) {
      setLogoutError(message(failure));
    }
  }
  return <>
    <header className="header"><div className="header-inner">
      <Logo />
      <nav className="main-nav" aria-label="Рабочие разделы"><a href="/">Гостевая</a><a href="/kitchen">Кухня</a><a href="/admin">Управление</a></nav>
      {user && <button className="button subtle" onClick={signOut}><LogOut size={17} />Выйти</button>}
    </div></header>
    <main className="wrap staff">
      <h1 className="page-title">{title}</h1>
      <ErrorMessage>{error || logoutError}</ErrorMessage>
      {loading ? <p role="status">Загружаем…</p> : !user ? <div className="surface auth-surface"><AuthForm onSuccess={setUser} registration={false} /></div>
       : roles.includes(user.role) ? children(user)
       : <div className="surface"><p>Для этого раздела нужна учётная запись сотрудника.</p><button className="button primary" onClick={signOut}>Войти под другой учётной записью</button></div>}
    </main>
  </>;
}
