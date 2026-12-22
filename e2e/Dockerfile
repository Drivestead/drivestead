# File: e2e/Dockerfile
# Test tooling only: nothing here goes into the Drivestead image.
# The official Playwright image has a browser matching the pinned library;
# keep the tag below and @playwright/test in package.json on the same version.
FROM mcr.microsoft.com/playwright:v1.66.1-noble@sha256:6e51ecafc37cbc4a35e851b5610767561f89e7f0de7d2e91032b74a24f854199
WORKDIR /work
COPY package.json package-lock.json ./
RUN npm ci --no-audit --no-fund && mkdir results && chown pwuser:pwuser results
COPY playwright.config.js ./
COPY tests/ tests/
# Playwright empties its output folder at start, so give it one inside results/.
ENV E2E_RESULTS=/work/results/artifacts
USER pwuser
CMD ["npx", "--no-install", "playwright", "test"]
