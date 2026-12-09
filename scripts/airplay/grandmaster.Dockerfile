FROM debian:12-slim@sha256:e67eeead736ff7bbe258ef088bff683635c561b1fcfefad0806c1df4ab49ce0e
RUN apt-get update && apt-get install -y --no-install-recommends linuxptp && rm -rf /var/lib/apt/lists/*
ENTRYPOINT ["ptp4l"]
