// Небольшие улучшения UI. Никаких зависимостей и inline-скриптов —
// страница остаётся полностью работоспособной и без JavaScript.
(function () {
    "use strict";

    function toast(text) {
        var el = document.createElement("div");
        el.className = "toast";
        el.textContent = text;
        document.body.appendChild(el);
        setTimeout(function () { el.remove(); }, 1800);
    }

    // Подтверждение удаления.
    document.querySelectorAll("form.js-confirm").forEach(function (form) {
        form.addEventListener("submit", function (event) {
            if (!window.confirm(form.dataset.confirm || "Подтвердите действие")) {
                event.preventDefault();
            }
        });
    });

    // Копирование полного URL маршрута.
    document.querySelectorAll(".js-copy").forEach(function (button) {
        button.addEventListener("click", function () {
            var value = button.dataset.copy || "";
            if (!navigator.clipboard) {
                toast(value);
                return;
            }
            navigator.clipboard.writeText(value).then(
                function () { toast("Скопировано: " + value); },
                function () { toast("Не удалось скопировать"); }
            );
        });
    });

    // Живой предпросмотр правила на форме маршрута.
    var pathInput = document.getElementById("path");
    var targetInput = document.getElementById("target_url");
    var previewSource = document.getElementById("preview-source");
    var previewTarget = document.getElementById("preview-target");

    if (pathInput && targetInput && previewSource && previewTarget) {
        var base = previewSource.textContent.split(pathInput.value || "/github")[0];

        var update = function () {
            var path = pathInput.value.trim() || "/github";
            var target = targetInput.value.trim().replace(/\/+$/, "") || "https://api.github.com";
            previewSource.textContent = base + path + "/v3/users";
            previewTarget.textContent = target + "/v3/users";
        };

        pathInput.addEventListener("input", update);
        targetInput.addEventListener("input", update);
    }
})();
