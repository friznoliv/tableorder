"use client";

import { FormEvent, useEffect, useState } from "react";
import { Plus } from "lucide-react";
import { api, message } from "../lib/api";
import { categories, Dish, formatDate, money, Order, Report, Reservation, Review, Role, roleLabel, stamp, statusLabel, Table, User } from "../lib/model";
import { ErrorMessage, StaffFrame } from "./common";

const tabs = [
  ["report", "Сводка"], ["dishes", "Меню"], ["tables", "Столики"],
  ["reservations", "Брони"], ["orders", "Заказы"], ["reviews", "Отзывы"], ["users", "Пользователи"],
] as const;
type Tab = (typeof tabs)[number][0];

const endpoints: Record<Tab, string> = {
  report: "analytics/summary", dishes: "menu/admin/dishes", tables: "booking/tables",
  reservations: "reservations", orders: "orders", reviews: "reviews?all=true", users: "identity/users",
};

export function Admin() {
  return <StaffFrame title="Управление рестораном" roles={["admin", "manager"]}>{(user) => <Dashboard user={user} />}</StaffFrame>;
}

function Dashboard({ user }: { user: User }) {
  const [tab, setTab] = useState<Tab>("report");
  return <>
    <div className="filters staff-tabs">{tabs.filter(([id]) => id !== "users" || user.role === "admin").map(([id, name]) =>
      <button key={id} className={`filter ${tab === id ? "selected" : ""}`} aria-pressed={tab === id} onClick={() => setTab(id)}>{name}</button>)}</div>
    <Panel key={tab} tab={tab} user={user} />
  </>;
}

type Data = Report | Dish[] | Table[] | Reservation[] | Order[] | Review[] | User[];

function Panel({ user, tab }: { user: User; tab: Tab }) {
  const [data, setData] = useState<Data | null>(null);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [busy, setBusy] = useState(false);
  const [revision, update] = useState(0);
  const [editor, setEditor] = useState<Dish | Table | "new" | null>(null);

  useEffect(() => {
    let active = true;
    api<Data>(endpoints[tab]).then((value) => { if (active) setData(value); })
      .catch((failure) => { if (active) setError(message(failure)); });
    return () => { active = false; };
  }, [tab, revision]);

  async function change(path: string, method: string, input?: unknown) {
    setBusy(true);
    setError("");
    setNotice("");
    try {
      await api(path, method, input);
      setEditor(null);
      setNotice("Изменения сохранены");
      update((value) => value + 1);
    } catch (failure) { setError(message(failure)); }
    finally { setBusy(false); }
  }

  function save(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const fields = new FormData(event.currentTarget);
    const id = typeof editor === "object" ? editor?.id ?? "" : "";
    const path = endpoints[tab] + (id ? "/" + id : "");
    const input = tab === "dishes" ? {
      name: fields.get("name"), description: fields.get("description"), category: fields.get("category"),
      price: Math.round(Number(fields.get("price")) * 100), minutes: Number(fields.get("minutes")),
      available: fields.get("available") === "on", image: fields.get("image"),
    } : { name: fields.get("name"), hall: fields.get("hall"), capacity: Number(fields.get("capacity")), active: fields.get("active") === "on" };
    void change(path, id ? "PUT" : "POST", input);
  }

  return <>
    <ErrorMessage>{error}</ErrorMessage>
    {notice && <p className="feedback success" role="status">{notice}</p>}
    {!data && !error ? <p role="status">Загружаем данные…</p> : null}
    {tab === "report" && data && <Metrics report={data as Report} />}
    {tab === "dishes" && Array.isArray(data) && <>
      <div className="row spread staff-heading"><h2>Позиции меню</h2><button className="button primary" onClick={() => setEditor("new")}><Plus size={17} />Добавить блюдо</button></div>
      {editor && <DishForm dish={editor === "new" ? undefined : editor as Dish} cancel={() => setEditor(null)} save={save} busy={busy} />}
      <div className="record-list">{(data as Dish[]).map((dish) => <article className="surface record row spread" key={dish.id}>
        <div><h3>{dish.name}</h3><p>{dish.category} · {dish.minutes} мин · {money(dish.price)}{!dish.available && " · Скрыто"}</p></div>
        <div className="row wrap-row"><button className="button outline" onClick={() => setEditor(dish)}>Изменить</button>
          <button className="button subtle" disabled={busy} onClick={() => { if (confirm("Удалить блюдо из меню?")) void change(endpoints.dishes + "/" + dish.id, "DELETE"); }}>Удалить</button>
        </div></article>)}</div>
    </>}
    {tab === "tables" && Array.isArray(data) && <>
      <div className="row spread staff-heading"><h2>Залы и столики</h2><button className="button primary" onClick={() => setEditor("new")}><Plus size={17} />Добавить столик</button></div>
      {editor && <TableForm table={editor === "new" ? undefined : editor as Table} cancel={() => setEditor(null)} save={save} busy={busy} />}
      <div className="record-list">{(data as Table[]).map((table) => <article className="surface record row spread" key={table.id}>
        <div><h3>{table.name}</h3><p>{table.hall} · {table.capacity} мест{!table.active && " · Закрыт"}</p></div>
        <button className="button outline" onClick={() => setEditor(table)}>Изменить</button>
      </article>)}</div>
    </>}
    {tab === "reservations" && Array.isArray(data) && <div className="record-list">
      {data.length === 0 && <p className="muted">Броней пока нет.</p>}
      {(data as Reservation[]).map((res) => <article className="surface record row spread" key={res.id}>
        <div><h3>{formatDate(res.date)} в {res.time}</h3><p>{res.guests} гостей · {res.status === "confirmed" ? "Подтверждена" : "Отменена"}</p></div>
        {res.status === "confirmed" && <button className="button outline" disabled={busy} onClick={() => { if (confirm("Отменить эту бронь?")) void change("reservations/" + res.id, "DELETE"); }}>Отменить</button>}
      </article>)}
    </div>}
    {tab === "orders" && Array.isArray(data) && <div className="record-list">
      {data.length === 0 && <p className="muted">Заказов пока нет.</p>}
      {(data as Order[]).map((order) => <article className="surface record row spread" key={order.id}>
        <div><h3>Заказ {order.id.slice(0, 7).toUpperCase()}</h3>
          <p>{stamp(order.created_at)} · {money(order.total)} · {statusLabel[order.status]}</p>
          <p>{order.items.map((item) => `${item.name} × ${item.quantity}`).join(", ")}</p></div>
        <div className="row wrap-row">
          {order.status === "ready" && <button disabled={busy} className="button primary" onClick={() => change("orders/" + order.id, "PATCH", { status: "served" })}>Выдать заказ</button>}
          {order.status === "served" && <button disabled={busy} className="button primary" onClick={() => change("orders/" + order.id, "PATCH", { status: "closed" })}>Закрыть заказ</button>}
          {["created", "confirmed", "paid"].includes(order.status) && <button disabled={busy} className="button outline" onClick={() => { if (confirm("Отменить этот заказ?")) void change("orders/" + order.id, "PATCH", { status: "cancelled" }); }}>Отменить</button>}
        </div>
      </article>)}
    </div>}
    {tab === "reviews" && Array.isArray(data) && <div className="record-list">
      {data.length === 0 && <p className="muted">Отзывов пока нет.</p>}
      {(data as Review[]).map((review) => <article className="surface record row spread" key={review.id}>
        <div><h3>{review.stars}/5 · {review.status === "pending" ? "На модерации" : review.status === "approved" ? "Опубликован" : "Отклонён"}</h3><p>{review.text}</p></div>
        {review.status === "pending" && <div className="row wrap-row">
          <button disabled={busy} className="button primary" onClick={() => change("reviews/" + review.id, "PATCH", { status: "approved" })}>Опубликовать</button>
          <button disabled={busy} className="button outline" onClick={() => change("reviews/" + review.id, "PATCH", { status: "rejected" })}>Отклонить</button>
        </div>}
      </article>)}
    </div>}
    {tab === "users" && Array.isArray(data) && <div className="record-list">
      {(data as User[]).map((account) => <article className="surface record row spread" key={account.id}>
        <div><h3>{account.name}</h3><p>{account.email}</p></div>
        <label className="inline-field">Роль<select disabled={busy || account.id === user.id} value={account.role} onChange={(event) => change("identity/users/" + account.id, "PATCH", { role: event.target.value })}>
          {Object.entries(roleLabel).map(([role, name]) => <option value={role as Role} key={role}>{name}</option>)}
        </select></label>
      </article>)}
    </div>}
  </>;
}

function Metrics({ report }: { report: Report }) {
  return <>
    <div className="metric-grid">
      <div className="surface metric"><span>Завершённые заказы</span><strong>{report.orders}</strong></div>
      <div className="surface metric"><span>Выручка</span><strong>{money(report.revenue)}</strong></div>
      <div className="surface metric"><span>Подтверждённые брони</span><strong>{report.reservations}</strong></div>
    </div>
    <section className="surface secondary-section"><h2>Популярные блюда</h2>
      {report.popular.length ? <ul className="order-lines">{report.popular.map((item) => <li key={item.name}>{item.name}<span>{item.quantity} порций</span></li>)}</ul> : <p className="muted">Появятся после завершения заказов.</p>}
    </section>
  </>;
}

type FormProps = { cancel: () => void; save: (event: FormEvent<HTMLFormElement>) => void; busy: boolean };

function DishForm({ dish, cancel, save, busy }: FormProps & { dish?: Dish }) {
  return <form className="surface staff-form stack" key={dish?.id ?? "new"} onSubmit={save}>
    <h3>{dish ? "Редактировать блюдо" : "Новое блюдо"}</h3>
    <div className="fields two">
      <label>Название<input name="name" required maxLength={70} defaultValue={dish?.name} /></label>
      <label>Категория<select name="category" defaultValue={dish?.category ?? categories[0]}>{categories.map((name) => <option key={name}>{name}</option>)}</select></label>
      <label>Цена, ₽<input name="price" type="number" step="0.01" min={1} max={1000000} required defaultValue={dish && dish.price / 100} /></label>
      <label>Время, мин<input name="minutes" type="number" min={1} max={180} required defaultValue={dish?.minutes ?? 15} /></label>
    </div>
    <label>Описание<textarea name="description" rows={2} maxLength={250} defaultValue={dish?.description} /></label>
    <div className="fields two">
      <label>Изображение<select name="image" defaultValue={dish?.image ?? ""}>
        <option value="">Без изображения</option><option value="pasta">Тальятелле</option><option value="burrata">Буррата</option>
        <option value="tart">Тарт</option><option value="lemonade">Лимонад</option></select></label>
      <label className="check"><input name="available" type="checkbox" defaultChecked={dish?.available ?? true} />Показывать в меню</label>
    </div>
    <div className="row"><button className="button primary" disabled={busy}>Сохранить блюдо</button><button type="button" className="button outline" onClick={cancel}>Закрыть</button></div>
  </form>;
}

function TableForm({ table, cancel, save, busy }: FormProps & { table?: Table }) {
  return <form className="surface staff-form stack" key={table?.id ?? "new"} onSubmit={save}>
    <h3>{table ? "Редактировать столик" : "Новый столик"}</h3>
    <div className="fields two">
      <label>Название<input name="name" required defaultValue={table?.name} /></label>
      <label>Зал<input name="hall" required defaultValue={table?.hall} /></label>
      <label>Мест<input name="capacity" type="number" min={1} max={12} required defaultValue={table?.capacity ?? 2} /></label>
      <label className="check"><input name="active" type="checkbox" defaultChecked={table?.active ?? true} />Открыт для брони</label>
    </div>
    <div className="row"><button className="button primary" disabled={busy}>Сохранить столик</button><button type="button" className="button outline" onClick={cancel}>Закрыть</button></div>
  </form>;
}
