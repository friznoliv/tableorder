export type Role = "guest" | "cook" | "manager" | "admin";
export interface User { id: string; name: string; email: string; role: Role }
export interface Dish {
  id: string; name: string; description: string; category: string;
  price: number; minutes: number; available: boolean; image: string;
}
export interface Table { id: string; name: string; hall: string; capacity: number; active: boolean }
export interface Slot { time: string; tables: Table[] }
export interface Reservation {
  id: string; user_id: string; table_id: string; date: string; time: string; guests: number; status: string;
}
export interface LineInput { dish_id: string; quantity: number }
export interface Line extends LineInput { name: string; price: number; minutes: number }
export interface Order {
  id: string; user_id: string; reservation_id?: string; mode: "dine_in" | "pickup";
  items: Line[]; total: number; status: string; payment_status: string;
  created_at: string; history: { status: string; at: string }[];
}
export interface Payment { id: string; order_id: string; amount: number; status: string }
export interface TicketLine extends Line { ready: boolean }
export interface Ticket {
  id: string; status: string; mode: string; items: TicketLine[]; minutes: number; created_at: string;
}
export interface Notice { id: string; text: string; read: boolean; at: string }
export interface Review { id: string; dish_id: string; text: string; status: string; stars: number }
export interface Report { orders: number; revenue: number; reservations: number; popular: { name: string; quantity: number }[] }

export const categories = ["Закуски", "Горячее", "Десерты", "Напитки"];

export const statusLabel: Record<string, string> = {
  created: "Ждёт оплаты", paid: "Оплачен", confirmed: "Принят", queued: "В очереди",
  cooking: "Готовится", ready: "Готов", served: "Выдан", closed: "Завершён",
  cancelled: "Отменён", refunded: "Возврат оформлен", succeeded: "Оплачен", failed: "Оплата отклонена", pending: "Ожидает решения",
};

export const roleLabel: Record<Role, string> = { guest: "Гость", cook: "Повар", manager: "Менеджер", admin: "Администратор" };

export function money(value: number) {
  return new Intl.NumberFormat("ru-RU", {
    style: "currency", currency: "RUB", minimumFractionDigits: 0, maximumFractionDigits: 2,
  }).format(value / 100);
}

export function localDate(offset = 0) {
  const now = new Date();
  now.setUTCDate(now.getUTCDate() + offset);
  return new Intl.DateTimeFormat("sv-SE", { timeZone: process.env.NEXT_PUBLIC_RESTAURANT_TZ ?? "Asia/Yekaterinburg" }).format(now);
}

export function formatDate(date: string) {
  const [year, month, day] = date.split("-");
  return `${day}.${month}.${year}`;
}

export function stamp(value: string) {
  return new Intl.DateTimeFormat("ru-RU", { dateStyle: "short", timeStyle: "short",
    timeZone: process.env.NEXT_PUBLIC_RESTAURANT_TZ ?? "Asia/Yekaterinburg" }).format(new Date(value));
}
