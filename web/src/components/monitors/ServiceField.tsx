import { clsx } from "clsx";
import { useState } from "react";
import { Field, inputClass } from "../form";

/** Services reached through a URL (shoutrrr formats). */
const services: { name: string; url: string; hint: string }[] = [
  { name: "Pushover", url: "pushover://shoutrrr:API_TOKEN@USER_KEY/", hint: "API token of your Pushover application, and your user key." },
  { name: "Matrix", url: "matrix://USER:PASSWORD@matrix.example.com/?rooms=!ROOM_ID:example.com", hint: "A Matrix account that is in the room." },
  { name: "Microsoft Teams", url: "teams://?host=WORKFLOW_URL", hint: "In Teams, add the workflow that posts to a channel when a webhook request is received, and paste its address as it is." },
  { name: "Signal", url: "signal://USER:PASSWORD@HOST:8080/+SENDER/+RECIPIENT", hint: "Needs your own signal-cli-rest-api server." },
  { name: "Mattermost", url: "mattermost://mattermost.example.com/TOKEN", hint: "The last part of an incoming webhook's address." },
  { name: "Rocket.Chat", url: "rocketchat://chat.example.com/ID/TOKEN", hint: "The last two parts of an incoming webhook's address." },
  { name: "Zulip", url: "zulip://BOT_MAIL:BOT_KEY@zulip.example.com/?stream=alerts&topic=mindon", hint: "Write the @ in the bot's address as %40." },
  { name: "Google Chat", url: "googlechat://chat.googleapis.com/v1/spaces/SPACE/messages?key=KEY&token=TOKEN", hint: "A space's webhook address with googlechat:// in place of https://." },
  { name: "Home Assistant", url: "homeassistant://TOKEN@homeassistant.example.com", hint: "A long-lived access token." },
  { name: "Opsgenie", url: "opsgenie://api.opsgenie.com/API_KEY", hint: "Use api.eu.opsgenie.com for EU accounts." },
  { name: "PagerDuty", url: "pagerduty:///INTEGRATION_KEY", hint: "An Events API v2 integration key." },
  { name: "Bark", url: "bark://:DEVICE_KEY@api.day.app", hint: "The key shown in the Bark app." },
  { name: "Twilio SMS", url: "twilio://ACCOUNT_SID:AUTH_TOKEN@+FROM/+TO", hint: "Phone numbers with their country code." },
  { name: "Pushbullet", url: "pushbullet://API_TOKEN", hint: "An access token from Pushbullet's settings." },
];

const MASKED = "••••••";

export function ServiceField({ value, onChange }: { value?: string; onChange: (v: string) => void }) {
  const [picked, setPicked] = useState("");
  const s = services.find((x) => x.name === picked);
  const saved = value === MASKED;
  return (
    <>
      <Field label="Service">
        <select
          className={inputClass}
          value={picked}
          onChange={(e) => {
            const next = services.find((x) => x.name === e.target.value);
            // Fill in the pattern, but never over something typed.
            if (next && (!value || services.some((x) => x.url === value))) onChange(next.url);
            setPicked(e.target.value);
          }}
        >
          <option value="">{saved ? "Saved service" : "Choose a service, or paste a URL below"}</option>
          {services.map((x) => (
            <option key={x.name}>{x.name}</option>
          ))}
        </select>
      </Field>
      <Field
        label="Service URL"
        hint={
          saved ? (
            "Saved and encrypted. Type to replace it."
          ) : (
            <>
              {s && (
                <>
                  Replace the parts in capitals. {s.hint} <br />
                </>
              )}
              Any other{" "}
              <a className="text-link underline" href="https://shoutrrr.nickfedor.com/latest/services/overview/" target="_blank" rel="noreferrer">
                shoutrrr URL
              </a>{" "}
              works too. Stored encrypted.
            </>
          )
        }
      >
        <input
          className={clsx(inputClass, "font-mono text-[14px]")}
          autoComplete="off"
          spellCheck={false}
          value={value ?? ""}
          onFocus={(e) => saved && e.target.select()}
          onChange={(e) => onChange(e.target.value)}
          placeholder={s?.url ?? "pushover://…"}
        />
      </Field>
    </>
  );
}
