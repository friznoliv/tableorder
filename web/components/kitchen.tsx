"use client";

import { useEffect, useState } from "react";
import { Check, ChefHat, Clock3, Play } from "lucide-react";
import { api, message } from "../lib/api";
import { stamp, statusLabel, Ticket } from "../lib/model";
import { ErrorMessage, StaffFrame } from "./common";

export function Kitchen() {
  return <StaffFrame title="Экран кухни" roles={["cook", "manager", "admin"]}>{() => <Queue />}</StaffFrame>;
}

function Queue() {
  const [tickets, setTickets] = useState<Ticket[]>([]);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState("");
  const [loading, setLoading] = useState(true);
  useEffect(() => {
    let active = true;
    const sync = async () => {
      try {
        const list = await api<Ticket[]>("kitchen/tickets");
        if (active) { setTickets(list); setError(""); }
      } catch (failure) { if (active) setError(message(failure)); }
      finally { if (active) setLoading(false); }
    };
    void sync();
    const timer = setInterval(sync, 2200);
    return () => { active = false; clearInterval(timer); };
  }, []);
  async function change(ticket: Ticket, action: string, dishID = "") {
    setBusy(ticket.id);
    setError("");
    try {
      const updated = await api<Ticket>("kitchen/tickets/" + ticket.id, "PATCH", { action, dish_id: dishID });
      setTickets((list) => list.map((item) => item.id === updated.id ? updated : item));
    } catch (failure) { setError(message(failure)); }
    finally { setBusy(""); }
  }
  return <>
    <ErrorMessage>{error}</ErrorMessage>
    {loading && <p role="status">Загружаем заказы…</p>}
    {!loading && !tickets.length && <div className="surface empty"><ChefHat size={36} /><h2>Очередь пуста</h2><p>Здесь появятся оплаченные заказы.</p></div>}
    <div className="ticket-grid">
      {tickets.map((ticket) => <article className="surface ticket" key={ticket.id}>
        <div className="row spread"><h2>Заказ {ticket.id.slice(0, 7).toUpperCase()}</h2><span className={`status status-${ticket.status}`}>{statusLabel[ticket.status]}</span></div>
        <p className="ticket-meta"><Clock3 size={16} />{ticket.minutes} мин · {ticket.mode === "pickup" ? "Самовывоз" : "К столику"} · {stamp(ticket.created_at)}</p>
        <ul className="ticket-lines">
          {ticket.items.map((item) => <li className="row spread" key={item.dish_id}>
            <span>{item.name} × {item.quantity}</span>
            {item.ready ? <span className="prepared"><Check size={18} />Готово</span> : ticket.status === "cooking" &&
              <button className="button outline" disabled={busy !== ""} aria-label={`Готово: ${item.name}`} onClick={() => change(ticket, "prepare", item.dish_id)}>Готово</button>}
          </li>)}
        </ul>
        {ticket.status === "queued" && <button className="button primary" disabled={busy !== ""} onClick={() => change(ticket, "start")}><Play size={17} />Начать готовить</button>}
      </article>)}
    </div>
  </>;
}
