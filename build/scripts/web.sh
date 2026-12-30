#!/usr/bin/env bash
set -euo pipefail
npm run format:check
npm run test:format
npm run lint
npm test -- --reporter=default --reporter=junit --outputFile.junit=/reports/unit.xml
npm run validate:api
