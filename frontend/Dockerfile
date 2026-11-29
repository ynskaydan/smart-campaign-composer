FROM node:26.13.1-alpine3.24 AS deps
# Run as the image's non-root user "node".
RUN mkdir /app && chown node:node /app
USER node
WORKDIR /app
COPY --chown=node:node package.json package-lock.json ./
RUN npm ci --no-fund --no-audit
COPY --chown=node:node . .

# Dev server. Decided in D-09: it stays. Both SSE streams pass through its proxy.
FROM deps AS dev
EXPOSE 5173
CMD ["npm", "run", "dev", "--", "--host", "0.0.0.0", "--port", "5173"]
