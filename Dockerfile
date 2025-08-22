FROM golang:1.24-alpine AS builder

# Устанавливаем необходимые зависимости для сборки
RUN apk add --no-cache git gcc musl-dev sqlite-dev

# Устанавливаем рабочую директорию
WORKDIR /app

# Копируем модули Go и загружаем зависимости
COPY go.mod go.sum ./
RUN go mod download

# Копируем исходный код
COPY . .

# Компилируем приложение с включенным CGO и четко указываем статическую сборку
RUN CGO_ENABLED=1 GOOS=linux go build -a -tags musl -ldflags "-linkmode external -extldflags '-static'" -o tunnel-fox ./cmd/main.go

# Используем многоэтапную сборку для финального образа
FROM eclipse-temurin:17-jre-alpine

# Устанавливаем необходимые пакеты включая Node.js, npm, git и openssh-client
RUN apk add --no-cache ca-certificates tzdata sqlite-libs curl bash nodejs npm git openssh-client

# Устанавливаем rospo для SSH туннелирования
RUN curl -L https://github.com/ferama/rospo/releases/latest/download/rospo-linux-amd64 -o rospo && \
    chmod +x rospo && \
    mv rospo /usr/local/bin/

# Устанавливаем xray-core для V2Ray функциональности
RUN curl -L --output xray.zip https://github.com/XTLS/Xray-core/releases/latest/download/Xray-linux-64.zip && \
    unzip xray.zip && \
    chmod +x xray && \
    mv xray /usr/local/bin/ && \
    rm -f xray.zip LICENSE README.md geoip.dat geosite.dat

# Устанавливаем 3proxy для прокси функциональности
RUN apk add --no-cache make gcc git musl-dev && \
    git clone https://github.com/z3apa3a/3proxy && \
    cd 3proxy && \
    ln -s Makefile.Linux Makefile && \
    make && \
    cp bin/3proxy /usr/local/bin/ && \
    cd .. && \
    rm -rf 3proxy && \
    apk del make gcc git musl-dev

# Создаем пользователя, от имени которого будет запускаться приложение
RUN adduser -D -g '' appuser

# Устанавливаем Codex глобально
RUN npm install -g @openai/codex

# Создаем конфигурацию Codex для пользователя appuser
USER appuser
RUN mkdir -p ~/.codex && \
    echo '{\
  "model": "o4-mini",\
  "provider": "openai",\
  "providers": {\
    "openai": {\
      "name": "OpenAI",\
      "baseURL": "https://api.openai.com/v1",\
      "envKey": "OPENAI_API_KEY"\
    }\
  },\
  "history": {\
    "maxSize": 1000,\
    "saveHistory": true,\
    "sensitivePatterns": []\
  }\
}' > ~/.codex/config.json

# Возвращаемся к root для установки приложения
USER root

WORKDIR /app

# Копируем бинарный файл из предыдущего этапа
COPY --from=builder /app/tunnel-fox /app/
# Копируем jenkins-cli.jar
COPY jenkins-cli.jar /app/jenkins-cli.jar

# Создаем директорию для данных и конфигурационных файлов
RUN mkdir -p /app/config /app/data && chown -R appuser:appuser /app

# Переключаемся на пользователя с ограниченными правами
USER appuser

# Устанавливаем переменную окружения для jenkins-cli.jar
ENV JENKINS_JAR_PATH=/app/jenkins-cli.jar

# Проверяем работу Node.js и Codex
RUN node --version && npm --version && codex --version

# Устанавливаем точку входа
ENTRYPOINT ["/app/tunnel-fox"]

# Документация о необходимых переменных окружения
# GROUP_TOPICS - Формат: topic1:chatId1,topic2:chatId2 (опционально)
# SSH_TUNNEL_HOST - SSH сервер для туннелей (server.example.com)
# SSH_TUNNEL_USER - SSH пользователь для туннелей
# SSH_TUNNEL_PORT - SSH порт (по умолчанию 22)
# SSH_TUNNEL_KEY_PATH - Путь к SSH ключу (опционально)
# SSH_TUNNEL_PASSWORD - SSH пароль (опционально, альтернатива ключу)

# Build image: docker build -t tunnel-fox/tunnel-fox:latest .
