// Saves the choice of the theme control and applies it at once. The server
// renders the saved choice and CSS follows the system, so this file plays no
// part in the first paint. It uses old syntax to run on old devices.
document.addEventListener("click", function (event) {
  var button = event.target.closest && event.target.closest("[data-theme-choice]");
  if (!button) return;
  var theme = button.getAttribute("data-theme-choice");
  var name = button.closest("[data-theme-cookie]").getAttribute("data-theme-cookie");
  var age = theme === "system" ? 0 : 31536000;
  var secure = location.protocol === "https:" ? "; Secure" : "";
  document.cookie = name + "=" + theme + "; Path=/; Max-Age=" + age + "; SameSite=Lax" + secure;
  document.documentElement.setAttribute("data-theme", theme);
  var buttons = document.querySelectorAll("[data-theme-choice]");
  for (var i = 0; i < buttons.length; i++) {
    buttons[i].setAttribute("aria-pressed", String(buttons[i].getAttribute("data-theme-choice") === theme));
  }
  var menu = button.closest("details");
  if (menu) menu.removeAttribute("open");
});
