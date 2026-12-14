"""Create an administrator using Compose, or an explicitly selected demo API."""

import getpass
import json
import os
import ssl
import subprocess
import sys
from urllib.error import HTTPError, URLError
from urllib.request import Request, urlopen


def create_via_demo_api(base, email, password):
    body = json.dumps({"email": email, "password": password, "role": "admin"}).encode()
    request = Request(base.rstrip("/") + "/register", data=body,
                      headers={"Content-Type": "application/json"})
    try:
        ca_file = os.environ.get("SSL_CERT_FILE")
        context = ssl.create_default_context(cafile=ca_file) if base.startswith("https://") else None
        with urlopen(request, context=context, timeout=10) as response:
            if response.status != 201 or json.load(response)["user"]["role"] != "admin":
                sys.exit("API не подтвердил создание администратора.")
    except HTTPError as error:
        if error.code == 400:
            sys.exit("Проверьте адрес почты. Для нового аккаунта нужна свободная почта.")
        sys.exit(f"Booking API вернул HTTP {error.code}.")
    except FileNotFoundError:
        sys.exit("Проверьте путь к сертификату в SSL_CERT_FILE.")
    except (URLError, TimeoutError):
        sys.exit("Не удалось получить ответ от booking API. Проверьте адрес и попробуйте войти в веб.")


def main():
    email = input("Почта нового администратора: ").strip()
    password = getpass.getpass("Пароль: ")
    if not email or not 1 <= len(password.encode("utf-8")) <= 72:
        sys.exit("Укажите почту и пароль длиной от 1 до 72 байт.")
    if password != getpass.getpass("Повторите пароль: "):
        sys.exit("Пароли не совпадают.")
    base = os.environ.get("BOOKING_URL")
    if base:
        create_via_demo_api(base, email, password)
    else:
        try:
            subprocess.run(
                ["docker", "compose", "exec", "-T", "api", "room-booking", "create-admin"],
                input=json.dumps({"email": email, "password": password}).encode(),
                check=True,
            )
        except FileNotFoundError:
            sys.exit("Для локального создания администратора нужен Docker с Compose.")
        except subprocess.CalledProcessError:
            sys.exit("Создание не подтверждено. Проверьте вход и роль. Для новой записи нужна свободная почта.")
    print("Аккаунт администратора создан. Войдите в веб с этой почтой и паролем.")


if __name__ == "__main__":
    main()
