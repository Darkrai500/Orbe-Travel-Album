#!/bin/bash

# Script para iniciar la aplicación Orbe de forma automática

echo "🚀 Iniciando Orbe..."

# Verificar si existe el archivo .env, si no, crearlo a partir de .env.example
if [ ! -f .env ]; then
    echo "⚠️  Archivo .env no encontrado. Creando uno a partir de .env.example..."
    if [ -f .env.example ]; then
        cp .env.example .env
        echo "✅ Archivo .env creado. Puedes ajustarlo más adelante si necesitas configuraciones específicas."
    else
        echo "❌ Error: No se encontró .env.example. Asegúrate de estar en la raíz del proyecto."
        exit 1
    fi
else
    echo "✅ Archivo .env verificado."
fi

# Verificar si Docker está instalado
if ! command -v docker &> /dev/null; then
    echo "❌ Error: Docker no está instalado. Por favor, instala Docker para continuar."
    exit 1
fi

echo "🐳 Levantando la base de datos Postgres y el servidor con Docker Compose..."
docker compose up --build
