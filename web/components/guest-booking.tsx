"use client";

import { useEffect, useState } from "react";
import { CalendarDays, Check, Clock3, UsersRound } from "lucide-react";
import { api, message } from "../lib/api";
import { formatDate, localDate, Reservation, Slot, Table, User } from "../lib/model";
import { ErrorMessage } from "./common";

export function BookingView({ user, signIn }: { user: User | null; signIn: () => void }) {
  const [date, setDate] = useState("");
  const [guests, setGuests] = useState(2);
  const [slots, setSlots] = useState<Slot[] | null>(null);
  const [time, setTime] = useState("");
  const [table, setTable] = useState<Table | null>(null);
  const [existing, setExisting] = useState<Reservation[]>([]);
  const [edit, setEdit] = useState("");
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [pending, setPending] = useState(false);
  const [revision, setRevision] = useState(0);

  useEffect(() => { setDate(localDate()); }, []);
  useEffect(() => {
    if (!date) return;
    let current = true;
    setSlots(null);
    api<Slot[]>(`reservations/availability?date=${encodeURIComponent(date)}&guests=${guests}&reservation_id=${encodeURIComponent(edit)}`)
      .then((value) => { if (current) setSlots(value); })
      .catch((failure) => { if (current) { setError(message(failure)); setSlots([]); } });
    return () => { current = false; };
  }, [date, guests, revision, edit]);
  useEffect(() => {
    let current = true;
    if (user) void api<Reservation[]>("reservations").then((value) => { if (current) setExisting(value); })
      .catch((failure) => { if (current) setError(message(failure)); });
    else setExisting([]);
    return () => { current = false; };
  }, [user, revision]);

  function resetChoice() { setError(""); setTable(null); setTime(""); }
  async function book() {
    if (!user) { signIn(); return; }
    if (!table || !time) return;
    setPending(true);
    setError("");
    try {
      const path = edit ? "reservations/" + edit : "reservations";
      await api<Reservation>(path, edit ? "PATCH" : "POST", { table_id: table.id, date, time, guests });
      setNotice(edit ? "Бронь обновлена" : "Столик забронирован");
      setEdit("");
      resetChoice();
      setRevision((value) => value + 1);
    } catch (failure) {
      setError(message(failure));
      setRevision((value) => value + 1);
    } finally { setPending(false); }
  }

  async function cancel(reservation: Reservation) {
    if (!confirm("Отменить эту бронь?")) return;
    setError("");
    try {
      await api("reservations/" + reservation.id, "DELETE");
      if (edit === reservation.id) setEdit("");
      setNotice("Бронь отменена");
      setRevision((value) => value + 1);
    } catch (failure) { setError(message(failure)); }
  }

  const tables = slots?.find((slot) => slot.time === time)?.tables ?? [];
  return <>
    <h1 className="page-title">{edit ? "Изменить бронь" : "Забронировать столик"}</h1>
    <p className="page-intro">Выберите дату, время и столик. Бронь действует два часа.</p>
    <div className="checkout-grid">
      <section className="surface booking-form">
        <div className="fields two">
          <label><span><CalendarDays size={17} />Дата</span><input aria-label="Дата" type="date" min={localDate()} max={localDate(60)} value={date} onChange={(event) => { setDate(event.target.value); resetChoice(); }} /></label>
          <label><span><UsersRound size={17} />Гости</span><select aria-label="Гости" value={guests} onChange={(event) => { setGuests(+event.target.value); resetChoice(); }}>{[1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12].map((n) => <option key={n}>{n}</option>)}</select></label>
        </div>
        <h2>Время</h2>
        {slots === null ? <p role="status">Проверяем свободные столики…</p> : slots.filter((slot) => slot.tables.length).length
          ? <div className="filters">{slots.map((slot) => <button className={`filter ${time === slot.time ? "selected" : ""}`} key={slot.time} disabled={!slot.tables.length}
            aria-pressed={time === slot.time} onClick={() => { setTime(slot.time); setTable(null); }}>{slot.time}</button>)}</div>
          : <p className="muted">На эту дату нет подходящих столиков.</p>}
        {time && <><h2>Столик</h2><div className="table-grid">
          {tables.map((item) => <button className={`table-option ${table?.id === item.id ? "chosen" : ""}`} aria-pressed={table?.id === item.id} key={item.id} onClick={() => setTable(item)}>
            <strong>{item.name}</strong><span>{item.hall}</span><small>{item.capacity} мест</small>
          </button>)}
        </div></>}
        <ErrorMessage>{error}</ErrorMessage>
        {notice && <p className="feedback success" role="status"><Check size={18} />{notice}</p>}
      </section>
      <aside className="surface summary">
        <h2>Ваша бронь</h2>
        <p><CalendarDays size={17} />{date ? formatDate(date) : "Выберите дату"}</p><p><Clock3 size={17} />{time || "Выберите время"}</p>
        <p><UsersRound size={17} />Гостей: {guests}</p>
        {table && <p><strong>{table.name}, {table.hall.toLowerCase()}</strong></p>}
        <button className="button primary" disabled={!table || pending} onClick={book}>{pending ? "Сохраняем…" : edit ? "Сохранить бронь" : "Подтвердить бронь"}</button>
        {edit && <button className="text-button" onClick={() => { setEdit(""); resetChoice(); }}>Выйти из редактирования</button>}
      </aside>
    </div>
    {existing.length > 0 && <section className="secondary-section"><h2>Мои брони</h2>
      <div className="record-list">{existing.map((res) => <div className="surface record row spread" key={res.id}>
        <div><strong>{formatDate(res.date)} в {res.time}</strong><p>Гостей: {res.guests} · {res.status === "cancelled" ? "Отменена" : "Подтверждена"}</p></div>
        {res.status === "confirmed" && <div className="row wrap-row">
          <button className="button outline" onClick={() => { setEdit(res.id); setDate(res.date); setGuests(res.guests); resetChoice(); window.scrollTo(0, 0); }}>Изменить</button>
          <button className="button subtle" onClick={() => cancel(res)}>Отменить</button>
        </div>}
      </div>)}</div>
    </section>}
  </>;
}
