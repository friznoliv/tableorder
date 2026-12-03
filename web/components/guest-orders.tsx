"use client";

import { FormEvent, useEffect, useState } from "react";
import { Bell, Check, ChevronRight, CreditCard, LogOut, Minus, Plus, ShoppingBag, Star, Trash2 } from "lucide-react";
import { api, message, socketURL } from "../lib/api";
import { Dish, formatDate, LineInput, money, Notice, Order, Payment, Reservation, roleLabel, stamp, statusLabel, User } from "../lib/model";
import { ErrorMessage, Modal } from "./common";

const demo = process.env.NEXT_PUBLIC_DEMO_MODE !== "false";
const shortID = (id: string) => id.slice(0, 7).toUpperCase();

export function CartView({ user, menu, cart, update, signIn, back, complete }: {
  user: User | null; menu: Dish[]; cart: LineInput[]; update: (items: LineInput[], save?: boolean) => void;
  signIn: () => void; back: () => void; complete: (id: string) => void;
}) {
  const [mode, setMode] = useState<"pickup" | "dine_in">("pickup");
  const [reservation, setReservation] = useState("");
  const [reservations, setReservations] = useState<Reservation[]>([]);
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");
  useEffect(() => {
    let current = true;
    if (user) void api<Reservation[]>("reservations").then((value) => {
      if (current) setReservations(value.filter((item) => item.status === "confirmed"));
    }).catch((failure) => { if (current) setError(message(failure)); });
    return () => { current = false; };
  }, [user]);

  function quantity(dishID: string, value: number) {
    update(cart.map((item) => item.dish_id === dishID ? { ...item, quantity: value } : item).filter((item) => item.quantity > 0));
  }
  async function submit() {
    if (!user) { signIn(); return; }
    setError("");
    setPending(true);
    try {
      const order = await api<Order>("orders", "POST", { items: cart, mode, reservation_id: mode === "dine_in" ? reservation : "" });
      update([], false);
      complete(order.id);
    } catch (failure) { setError(message(failure)); }
    finally { setPending(false); }
  }

  const products = new Map(menu.map((dish) => [dish.id, dish]));
  const total = cart.reduce((sum, item) => sum + (products.get(item.dish_id)?.price ?? 0) * item.quantity, 0);
  return <>
    <h1 className="page-title">Корзина</h1>
    {!cart.length ? <div className="surface empty"><ShoppingBag size={34} /><h2>Корзина пуста</h2>
      <p>Выберите блюда в меню ресторана.</p><button className="button primary" onClick={back}>Перейти в меню</button></div>
      : <div className="checkout-grid">
        <section className="surface cart-items" aria-label="Блюда в корзине">
          {cart.map((item) => {
            const dish = products.get(item.dish_id);
            return <div key={item.dish_id} className="cart-record">
              <div><h3>{dish?.name ?? "Блюдо недоступно"}</h3>{dish && <p>{money(dish.price)} за порцию</p>}</div>
              <div className="stepper">
                <button aria-label={`Уменьшить количество ${dish?.name ?? ""}`} onClick={() => quantity(item.dish_id, item.quantity - 1)}><Minus size={16} /></button>
                <span>{item.quantity}</span>
                <button aria-label={`Увеличить количество ${dish?.name ?? ""}`} disabled={item.quantity >= 20} onClick={() => quantity(item.dish_id, item.quantity + 1)}><Plus size={16} /></button>
              </div>
              <strong>{dish ? money(dish.price * item.quantity) : "—"}</strong>
              <button className="icon-button" aria-label={`Удалить ${dish?.name ?? "блюдо"}`} onClick={() => quantity(item.dish_id, 0)}><Trash2 size={18} /></button>
            </div>;
          })}
        </section>
        <aside className="surface summary checkout">
          <h2>Оформление</h2>
          <label>Получение<select value={mode} onChange={(event) => setMode(event.target.value as typeof mode)}>
            <option value="pickup">Самовывоз</option><option value="dine_in">К столику</option></select></label>
          {mode === "dine_in" && <label>Бронь<select aria-label="Бронь" value={reservation} onChange={(event) => setReservation(event.target.value)}>
            <option value="">Выберите бронь</option>
            {reservations.map((item) => <option value={item.id} key={item.id}>{formatDate(item.date)} в {item.time}</option>)}
          </select></label>}
          {mode === "dine_in" && user && !reservations.length && <p className="muted">Сначала забронируйте столик.</p>}
          <div className="row spread sum"><span>Итого</span><strong>{money(total)}</strong></div>
          <ErrorMessage>{error}</ErrorMessage>
          <button className="button primary" onClick={submit} disabled={pending || (Boolean(user) && mode === "dine_in" && !reservation) || cart.some((item) => !products.has(item.dish_id))}>
            {pending ? "Оформляем…" : "Оформить заказ"}
          </button>
        </aside>
      </div>}
  </>;
}

export function OrdersView({ user, loading, targetOrder, signIn }: {
  user: User | null; loading: boolean; targetOrder: string; signIn: () => void;
}) {
  const [orders, setOrders] = useState<Order[]>([]);
  const [selected, setSelected] = useState(targetOrder);
  const [error, setError] = useState("");
  const [initial, setInitial] = useState(true);
  const [payment, setPayment] = useState<Payment | null>(null);
  const [pending, setPending] = useState(false);
  const [notice, setNotice] = useState("");

  useEffect(() => {
    if (!user) return;
    let active = true;
    const sync = () => api<Order[]>("orders").then((list) => { if (active) setOrders(list); })
      .catch((failure) => { if (active) setError(message(failure)); })
      .finally(() => { if (active) setInitial(false); });
    void sync();
    const timer = setInterval(sync, 4500);
    return () => { active = false; clearInterval(timer); };
  }, [user]);

  useEffect(() => {
    if (!user || !selected) return;
    let socket: WebSocket;
    let reconnect: ReturnType<typeof setTimeout>;
    let active = true;
    const open = () => {
      if (!active) return;
      socket = new WebSocket(socketURL(selected));
      socket.onmessage = (event) => {
        const value = JSON.parse(event.data) as Order;
        setOrders((list) => list.some((item) => item.id === value.id)
          ? list.map((item) => item.id === value.id ? value : item) : [value, ...list]);
      };
      socket.onclose = () => { if (active) reconnect = setTimeout(open, 2500); };
    };
    open();
    return () => { active = false; clearTimeout(reconnect); socket?.close(); };
  }, [selected, user]);

  async function startPayment(order: Order) {
    setPending(true);
    setError("");
    try { setPayment(await api<Payment>("payments", "POST", { order_id: order.id })); }
    catch (failure) { setError(message(failure)); }
    finally { setPending(false); }
  }
  async function finish(result: string) {
    if (!payment) return;
    setPending(true);
    setError("");
    try {
      await api("payments/" + payment.id + "/demo", "POST", { result });
      setPayment(null);
      setNotice(result === "succeeded" ? "Тестовый платёж принят. Обновляем заказ." : "Тестовый платёж отклонён. Можно повторить оплату.");
    } catch (failure) { setError(message(failure)); }
    finally { setPending(false); }
  }
  async function cancel(order: Order) {
    if (!confirm("Отменить этот заказ?")) return;
    setError("");
    try {
      const item = await api<Order>("orders/" + order.id, "PATCH", { status: "cancelled" });
      setOrders((list) => list.map((entry) => entry.id === item.id ? item : entry));
      setNotice("Заказ отменён");
    } catch (failure) { setError(message(failure)); }
  }

  return <>
    <h1 className="page-title">Мои заказы</h1>
    <ErrorMessage>{error}</ErrorMessage>
    {notice && <p className="feedback success" role="status"><Check size={18} />{notice}</p>}
    {loading || (user && initial) ? <p role="status">Загружаем заказы…</p> : !user
      ? <div className="surface empty"><ShoppingBag size={34} /><p>Войдите, чтобы просмотреть заказы.</p><button className="button primary" onClick={signIn}>Войти</button></div>
      : !orders.length ? <div className="surface empty"><ShoppingBag size={34} /><h2>Заказов пока нет</h2><p>Здесь появятся ваши блюда и их статус.</p></div>
      : <div className="record-list">{orders.map((order) => <article className="surface order-record" key={order.id}>
        <button className="order-toggle row spread" aria-expanded={selected === order.id} onClick={() => setSelected(selected === order.id ? "" : order.id)}>
          <div><h2>Заказ {shortID(order.id)}</h2><p>{stamp(order.created_at)} · {order.mode === "pickup" ? "Самовывоз" : "К столику"}</p></div>
          <div className="row"><span className={`status status-${order.status}`}>{statusLabel[order.status]}</span><strong>{money(order.total)}</strong><ChevronRight size={19} /></div>
        </button>
        {selected === order.id && <div className="order-detail">
          <ul className="order-lines">{order.items.map((item) => <li key={item.dish_id}>{item.name} × {item.quantity}<span>{money(item.price * item.quantity)}</span></li>)}</ul>
          <div className="timeline" aria-label="История статусов">{order.history.map((entry, index) => <span key={index}>{statusLabel[entry.status]}</span>)}</div>
          {order.payment_status === "refunded" && <p className="feedback success">Возврат оформлен</p>}
          <div className="row wrap-row">
            {order.status === "created" && <button className="button primary" disabled={pending} onClick={() => startPayment(order)}><CreditCard size={17} />{order.payment_status === "failed" ? "Повторить оплату" : "Перейти к оплате"}</button>}
            {["created", "confirmed", "paid"].includes(order.status) && <button className="button subtle" onClick={() => cancel(order)}>Отменить заказ</button>}
          </div>
          {order.status === "closed" && <ReviewForm order={order} />}
        </div>}
      </article>)}</div>}
    {payment && <Modal title="Оплата заказа" close={() => { if (!pending) setPayment(null); }}>
      <h2>Оплата заказа</h2>
      <p className="pay-amount">{money(payment.amount)}</p>
      <p>{demo ? "Тестовый платёж. Деньги не списываются." : "Ожидаем подтверждение от платёжного провайдера."}</p>
      <ErrorMessage>{error}</ErrorMessage>
      {demo && <div className="stack">
        <button className="button primary" disabled={pending} onClick={() => finish("succeeded")}>Подтвердить тестовый платёж</button>
        <button className="button outline" disabled={pending} onClick={() => finish("failed")}>Имитировать отказ</button>
      </div>}
    </Modal>}
  </>;
}

function ReviewForm({ order }: { order: Order }) {
  const [open, setOpen] = useState(false);
  const [notice, setNotice] = useState("");
  const [error, setError] = useState("");
  const [pending, setPending] = useState(false);
  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const fields = new FormData(event.currentTarget);
    setPending(true);
    setError("");
    try {
      await api("reviews", "POST", { order_id: order.id, dish_id: fields.get("dish"), stars: Number(fields.get("stars")), text: fields.get("text") });
      setNotice("Отзыв отправлен на модерацию");
      setOpen(false);
    } catch (failure) { setError(message(failure)); }
    finally { setPending(false); }
  }
  return <div className="review-form">
    {notice && <p className="feedback success" role="status">{notice}</p>}
    <button className="button outline" onClick={() => setOpen(!open)}><Star size={16} />{open ? "Свернуть" : "Оставить отзыв"}</button>
    {open && <form className="stack" onSubmit={submit}>
      <label>Блюдо<select name="dish">{order.items.map((item) => <option value={item.dish_id} key={item.dish_id}>{item.name}</option>)}</select></label>
      <label>Оценка<select name="stars">{[5, 4, 3, 2, 1].map((value) => <option key={value}>{value}</option>)}</select></label>
      <label>Отзыв<textarea name="text" required minLength={2} maxLength={700} /></label>
      <ErrorMessage>{error}</ErrorMessage>
      <button className="button primary" disabled={pending}>Отправить отзыв</button>
    </form>}
  </div>;
}

export function AccountView({ user, signIn, logout }: { user: User | null; signIn: () => void; logout: () => void }) {
  const [list, setList] = useState<Notice[]>([]);
  const [points, setPoints] = useState<number | null>(null);
  const [error, setError] = useState("");
  useEffect(() => {
    if (!user) return;
    let active = true;
    api<Notice[]>("notifications").then((value) => { if (active) setList(value); })
      .catch((failure) => { if (active) setError(message(failure)); });
    api<{ points: number }>("loyalty").then((value) => { if (active) setPoints(value.points); })
      .catch((failure) => { if (active) setError(message(failure)); });
    return () => { active = false; };
  }, [user]);
  async function read(id: string) {
    try {
      await api("notifications/" + id, "PATCH");
      setList((current) => current.map((item) => item.id === id ? { ...item, read: true } : item));
    } catch (failure) { setError(message(failure)); }
  }

  return <>
    <h1 className="page-title">Аккаунт</h1>
    <ErrorMessage>{error}</ErrorMessage>
    {!user ? <div className="surface empty"><p>Войдите в аккаунт TableOrder.</p><button className="button primary" onClick={signIn}>Войти</button></div> :
      <div className="checkout-grid"><section className="surface stack account-card">
        <h2><Bell size={20} />Уведомления</h2>
        {!list.length && <p className="muted">Новых уведомлений пока нет.</p>}
        {list.map((notice) => <div className="row spread notice" key={notice.id}>
          <div><strong>{notice.text}</strong><p>{stamp(notice.at)}</p></div>
          {!notice.read && <button className="icon-button" aria-label="Отметить прочитанным" onClick={() => read(notice.id)}><Check size={18} /></button>}
        </div>)}
      </section>
      <aside className="surface summary account-card"><h2>{user.name}</h2><p>{user.email}</p><p>{roleLabel[user.role]}</p>
        {points !== null && <p className="points"><Star size={19} />{points} баллов</p>}
        <button className="button outline" onClick={logout}><LogOut size={17} />Выйти</button>
      </aside></div>}
  </>;
}
