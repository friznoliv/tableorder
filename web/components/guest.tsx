"use client";

import { useEffect, useRef, useState } from "react";
import { CalendarDays, ChefHat, Clock3, Menu as MenuIcon, PackageCheck, Plus, Search, ShoppingBag, UserRound } from "lucide-react";
import { api, message } from "../lib/api";
import { categories, Dish, LineInput, money, User } from "../lib/model";
import { AuthForm, ErrorMessage, Logo, Modal, useUser } from "./common";
import { BookingView } from "./guest-booking";
import { AccountView, CartView, OrdersView } from "./guest-orders";

type View = "menu" | "booking" | "orders" | "cart" | "account";
const views: View[] = ["menu", "booking", "orders", "cart", "account"];
const MENU_ORDER = ["pasta", "burrata", "tart", "lemonade"];

function readView(): View {
  const name = window.location.hash.slice(1) as View;
  return views.includes(name) ? name : "menu";
}

export function Guest({ initialMenu }: { initialMenu: Dish[] | null }) {
  const [view, setView] = useState<View>("menu");
  const [nav, setNav] = useState(false);
  const [menu, setMenu] = useState(initialMenu ?? []);
  const [menuError, setMenuError] = useState("");
  const [loadingMenu, setLoadingMenu] = useState(initialMenu === null);
  const [cart, setCart] = useState<LineInput[]>([]);
  const cartRef = useRef<LineInput[]>([]);
  const [authOpen, setAuthOpen] = useState(false);
  const [feedback, setFeedback] = useState("");
  const [targetOrder, setTargetOrder] = useState("");
  const { user, setUser, loading, error } = useUser();

  useEffect(() => {
    const sync = () => { setView(readView()); setNav(false); };
    sync();
    window.addEventListener("hashchange", sync);
    try {
      const value = JSON.parse(localStorage.getItem("tableorder_cart") ?? "[]") as LineInput[];
      if (Array.isArray(value)) {
        cartRef.current = value;
        setCart(value);
      }
    } catch { /* start with an empty cart */ }
    if (initialMenu === null) void reload();
    return () => window.removeEventListener("hashchange", sync);
  }, [initialMenu]);

  useEffect(() => {
    if (!user || user.role !== "guest") return;
    let active = true;
    const pending = cartRef.current;
    if (pending.length) void api("cart", "PUT", pending).catch(() => undefined);
    else void api<LineInput[]>("cart").then((items) => {
      if (active && cartRef.current.length === 0) setCartLocally(items);
    }).catch(() => undefined);
    return () => { active = false; };
  }, [user]);

  useEffect(() => {
    if (!feedback) return;
    const timeout = setTimeout(() => setFeedback(""), 2400);
    return () => clearTimeout(timeout);
  }, [feedback]);

  async function reload() {
    setLoadingMenu(true);
    setMenuError("");
    try { setMenu(await api<Dish[]>("menu/dishes")); }
    catch (failure) { setMenuError(message(failure)); }
    finally { setLoadingMenu(false); }
  }

  function go(next: View) {
    setView(next);
    setNav(false);
    history.pushState(null, "", "#" + next);
    window.scrollTo({ top: 0, behavior: "instant" });
  }

  function setCartLocally(value: LineInput[]) {
    cartRef.current = value;
    setCart(value);
    localStorage.setItem("tableorder_cart", JSON.stringify(value));
  }

  function updateCart(value: LineInput[], save = true) {
    setCartLocally(value);
    if (user?.role === "guest" && save) void api("cart", "PUT", value).catch(() => undefined);
  }

  function add(id: string) {
    const existing = cartRef.current.find((entry) => entry.dish_id === id);
    if ((existing?.quantity ?? 0) >= 20 || (!existing && cartRef.current.length >= 24)) {
      setFeedback("Достигнут лимит корзины");
      return;
    }
    const next = cartRef.current.filter((entry) => entry.dish_id !== id);
    updateCart([...next, { dish_id: id, quantity: (existing?.quantity ?? 0) + 1 }]);
    setFeedback("Блюдо добавлено в корзину");
  }

  async function logout() {
    try {
      await api("auth/logout", "POST");
      setUser(null);
      setCartLocally([]);
      go("menu");
    } catch (failure) {
      setFeedback(message(failure));
    }
  }

  function onUser(value: User) {
    setUser(value);
    setAuthOpen(false);
  }

  const itemCount = cart.reduce((total, item) => total + item.quantity, 0);
  return <>
    <header className="header"><div className="header-inner">
      <Logo />
      <button className="icon-button mobile-nav" aria-label="Разделы" aria-expanded={nav} onClick={() => setNav(!nav)}><MenuIcon size={22} /></button>
      <nav className={`main-nav ${nav ? "expanded" : ""}`} aria-label="Главные разделы">
        {([[ "menu", "Меню" ], [ "booking", "Бронирование" ], [ "orders", "Мои заказы" ]] as const).map(([id, name]) =>
          <a href={"#" + id} key={id} aria-current={view === id ? "page" : undefined} onClick={(event) => { event.preventDefault(); go(id); }}>{name}</a>,
        )}
      </nav>
      <div className="header-actions">
        <button className="button subtle account-nav" onClick={() => user ? go("account") : setAuthOpen(true)} aria-label={user ? "Аккаунт" : "Войти"}><UserRound size={18} /><span>{user ? user.name.split(" ")[0] : "Войти"}</span></button>
        <button className="button primary cart-nav" aria-label={`Корзина, ${itemCount}`} onClick={() => go("cart")}><ShoppingBag size={18} /><span>Корзина</span><strong aria-label={`Позиций: ${itemCount}`}>{itemCount}</strong></button>
      </div>
    </div></header>
    <main>
      {view === "menu" && <div className="wrap">
        <section className="hero">
          <div className="hero-copy">
            <div className="eyebrow"><Clock3 size={15} /> Ежедневно с 12:00</div>
            <h1>Столик и заказ<br />в одном месте</h1>
            <p>Выберите столик в зале или на террасе. Закажите блюда к своему приходу или заберите их с собой.</p>
            <div className="hero-actions">
              <button className="button primary" onClick={() => go("booking")}><CalendarDays size={18} />Забронировать столик</button>
              <a className="button outline" href="#catalog">Посмотреть меню</a>
            </div>
          </div>
          <div className="hero-image" role="img" aria-label="Тальятелле с грибами и пармезаном" />
        </section>
        <MenuView dishes={menu} add={add} loading={loadingMenu} error={menuError} reload={reload} />
      </div>}
      {view !== "menu" && <div className="wrap inner-page">
        <ErrorMessage>{error}</ErrorMessage>
        {view === "booking" && <BookingView user={user} signIn={() => setAuthOpen(true)} />}
        {view === "cart" && <CartView user={user} menu={menu} cart={cart} update={updateCart}
          signIn={() => setAuthOpen(true)} back={() => go("menu")} complete={(order) => { setTargetOrder(order); go("orders"); }} />}
        {view === "orders" && <OrdersView user={user} loading={loading} targetOrder={targetOrder} signIn={() => setAuthOpen(true)} />}
        {view === "account" && <AccountView user={user} signIn={() => setAuthOpen(true)} logout={logout} />}
      </div>}
    </main>
    <footer><div className="wrap footer-inner"><Logo /><div><a href="/kitchen">Экран кухни</a><a href="/admin">Управление</a></div></div></footer>
    <div className={feedback ? "toast visible" : "toast"} role="status">{feedback}</div>
    {authOpen && <Modal title="Вход в TableOrder" close={() => setAuthOpen(false)}><AuthForm onSuccess={onUser} /></Modal>}
  </>;
}

function MenuView({ dishes, add, loading, error, reload }: {
  dishes: Dish[]; add: (id: string) => void; loading: boolean; error: string; reload: () => void;
}) {
  const [category, setCategory] = useState("");
  const [query, setQuery] = useState("");
  const [dishDetails, setDishDetails] = useState<Dish | null>(null);
  const list = [...dishes].filter((dish) => (!category || dish.category === category) &&
    `${dish.name} ${dish.description}`.toLocaleLowerCase("ru").includes(query.trim().toLocaleLowerCase("ru")))
    .sort((a, b) => (MENU_ORDER.indexOf(a.image) + 5) % 5 - (MENU_ORDER.indexOf(b.image) + 5) % 5);
  return <section className="catalog" id="catalog">
    <div className="section-head">
      <div><h2>Меню ресторана</h2><p>К столику или с собой</p></div>
      <label className="search"><Search size={20} /><input type="search" aria-label="Поиск по меню" placeholder="Поиск по меню" value={query} onChange={(event) => setQuery(event.target.value)} /></label>
    </div>
    <div className="filters" aria-label="Категории меню">
      {["", ...categories].map((item) => <button key={item} className={`filter ${category === item ? "selected" : ""}`} aria-pressed={category === item} onClick={() => setCategory(item)}>{item || "Все блюда"}</button>)}
    </div>
    {loading && <p role="status">Загружаем меню…</p>}
    <ErrorMessage>{error}</ErrorMessage>
    {error && <button className="button outline" onClick={reload}>Обновить меню</button>}
    {!loading && !error && !list.length && <div className="surface empty"><PackageCheck size={26} /><p>В этой подборке нет блюд. Попробуйте изменить поиск.</p></div>}
    <div className="dish-grid">{list.map((dish) =>
      <article className="dish" key={dish.id}>
        <button className="dish-photo-button" onClick={() => setDishDetails(dish)} aria-label={`О блюде ${dish.name}`}>
          <DishVisual dish={dish} />
        </button>
        <div className="dish-content"><p className="dish-category">{dish.category}</p><h3>{dish.name}</h3>
          <p className="dish-description">{dish.description}</p>
          <div className="dish-actions"><strong>{money(dish.price)}</strong><button className="button dish-add" aria-label={`Добавить ${dish.name}`} onClick={() => add(dish.id)}><Plus size={19} /></button></div>
        </div>
      </article>,
    )}</div>
    {dishDetails && <DishDetails dish={dishDetails} close={() => setDishDetails(null)} add={add} />}
  </section>;
}

export function DishVisual({ dish }: { dish: Dish }) {
  if (MENU_ORDER.includes(dish.image)) {
    return <div className={`dish-photo photo-${dish.image}`} role="img" aria-label={dish.name} />;
  }
  return <div className="dish-photo no-photo"><ChefHat size={36} aria-hidden /></div>;
}

function DishDetails({ dish, close, add }: { dish: Dish; close: () => void; add: (id: string) => void }) {
  const [reviews, setReviews] = useState<{ id: string; stars: number; text: string }[]>([]);
  useEffect(() => { void api<typeof reviews>("reviews?dish_id=" + dish.id).then(setReviews).catch(() => undefined); }, [dish.id]);
  return <Modal title={dish.name} close={close}><div className="dish-detail">
    <DishVisual dish={dish} /><h2>{dish.name}</h2><p>{dish.description}</p>
    <div className="row spread"><span className="muted">{dish.minutes} мин</span><button className="button primary" onClick={() => { add(dish.id); close(); }}>В корзину · {money(dish.price)}</button></div>
    {reviews.length > 0 && <><h3>Отзывы</h3>{reviews.map((review) => <p key={review.id}><strong>{review.stars}/5</strong> {review.text}</p>)}</>}
  </div></Modal>;
}
