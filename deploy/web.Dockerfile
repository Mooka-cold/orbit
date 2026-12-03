FROM node:24-alpine AS build
WORKDIR /app
COPY orbit-runtime-web/package*.json ./
RUN npm ci
COPY orbit-runtime-web/ ./
RUN npm run build

FROM node:24-alpine
WORKDIR /app
ENV NODE_ENV=production
COPY --from=build /app ./
EXPOSE 3000
CMD ["npm", "start"]
