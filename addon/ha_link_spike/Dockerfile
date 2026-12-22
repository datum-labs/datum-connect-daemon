ARG BUILD_FROM
FROM ${BUILD_FROM}

# Prebuilt static arm64 binary (ha-link/build.sh), so nothing compiles on the Green.
COPY bin/ha-link /usr/bin/ha-link
COPY run.sh /usr/bin/run.sh
RUN chmod a+x /usr/bin/ha-link /usr/bin/run.sh

CMD ["/usr/bin/run.sh"]
