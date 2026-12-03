import type { Metadata } from "next";
import "./style.css";

export const metadata: Metadata = {
  title: "TableOrder — меню и бронирование",
  description: "Посмотрите меню, забронируйте столик и закажите блюда в TableOrder.",
};

export default function RootLayout({ children }: Readonly<{ children: React.ReactNode }>) {
  return <html lang="ru"><body>{children}</body></html>;
}
