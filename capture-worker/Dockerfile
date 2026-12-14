FROM mcr.microsoft.com/playwright:v1.61.1-jammy

WORKDIR /app

# Install deps first so they cache when source changes. Keeping dev deps (tsx,
# typescript, @types/node) in the image since we run TS directly via tsx — no
# separate build step.
COPY package.json package-lock.json* ./
RUN npm ci

# App sources.
COPY tsconfig.json ./
COPY *.ts ./
COPY fixtures ./fixtures

ENV NODE_ENV=production
ENV PORT=8090
EXPOSE 8090

# Using tsx so we don't ship a separate build step for this thin service.
# Run node directly: npx as process 1 does not pass SIGTERM to the server, so
# the clean stop in server.ts never runs.
CMD ["node", "--import", "tsx", "server.ts"]
