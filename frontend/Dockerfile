# SvelteKit UI built with adapter-node, for `docker compose up` (see docker-compose.yml).
# Build context: frontend/.

FROM node:22-alpine AS build
WORKDIR /app
COPY package.json package-lock.json ./
RUN npm ci
COPY . .
RUN npm run build && npm prune --omit=dev

FROM node:22-alpine
WORKDIR /app
ENV NODE_ENV=production
COPY --from=build /app/build ./build
COPY --from=build /app/node_modules ./node_modules
COPY --from=build /app/package.json ./
USER node
# PUBLIC_API_URL (the API inside the compose network) and ORIGIN (the address
# the browser uses, needed for form actions) come from docker-compose.yml.
ENV PORT=3000
EXPOSE 3000
CMD ["node", "build"]
