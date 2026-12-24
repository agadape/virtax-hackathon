# Libraries that many servers for Node use, each in the versions that differ in
# how they keep random bytes, and two of them in a bundle.
ARG node=node:26-alpine
FROM $node
WORKDIR /app
RUN npm install --no-audit --no-fund nanoid@6 nanoid3@npm:nanoid@3 nanoid5@npm:nanoid@5 uuid@14 uuid8@npm:uuid@8 uuid11@npm:uuid@11 \
  uid@2 socket.io@4 base64id@2 ws@8 undici@7 esbuild && npm ls
RUN echo 'export { nanoid } from "nanoid5"; export { nanoid as another } from "nanoid3"; export { v4 } from "uuid8"; const pool = [], poolPtr = 0; export { pool, poolPtr };' > entry.mjs \
  && npx esbuild entry.mjs --bundle --platform=node --outfile=bundled.js && grep -nE "pool[0-9]*, *poolOffset|poolPtr[0-9]* =" bundled.js \
  && npx esbuild entry.mjs --bundle --platform=node --minify --outfile=minified.js
COPY libraries.js .
CMD ["node", "libraries.js"]
