FROM node:24-alpine AS build
WORKDIR /app
ENV NEXT_TELEMETRY_DISABLED=1
COPY package.json package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY . .
ARG NEXT_PUBLIC_WS_URL
ARG NEXT_PUBLIC_DEMO_MODE=true
ARG NEXT_PUBLIC_RESTAURANT_TZ=Asia/Yekaterinburg
ENV NEXT_PUBLIC_WS_URL=${NEXT_PUBLIC_WS_URL} NEXT_PUBLIC_DEMO_MODE=${NEXT_PUBLIC_DEMO_MODE} NEXT_PUBLIC_RESTAURANT_TZ=${NEXT_PUBLIC_RESTAURANT_TZ}
RUN npm run build

FROM node:24-alpine
WORKDIR /app
ENV NODE_ENV=production HOSTNAME=0.0.0.0 PORT=3000
COPY --from=build --chown=node:node /app/.next/standalone ./
COPY --from=build --chown=node:node /app/.next/static ./.next/static
COPY --from=build --chown=node:node /app/public ./public
USER node
EXPOSE 3000
CMD ["node", "server.js"]
