# Ubuntu's image comes with a user of its own, called ubuntu.
FROM ubuntu:26.04
RUN apt-get update \
  && apt-get install -y --no-install-recommends \
    bash ca-certificates curl g++ gcc git jq libc6-dev make openssl python3 tzdata unzip xz-utils zip \
  && rm -rf /var/lib/apt/lists/* \
  && userdel --remove ubuntu \
  && useradd --create-home --uid 1000 --shell /bin/bash errand
ENV LANG=C.UTF-8
USER errand
