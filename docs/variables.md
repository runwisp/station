# Variables and inputs

A script often needs values that don't belong in its text: a password, the address of the
shop, the version to deploy. Station can hand them to the script when it starts. Then you
can show the script to anyone, use it on several servers, and change a value without
touching the code.

Which kind you need depends on where the value comes from:

| The value | Example | Use |
| --- | --- | --- |
| is the same for every run | the address of the shop | [a variable](#variables) |
| is the same, but nobody should read it | a password or an API token | [a secret](#secrets) |
| differs from server to server | the domain each web server serves | [a runner variable](#runner-variables) |
| is chosen by the person who starts the run | the version to deploy | [an input](#inputs) |

The script reads all of them the same way, as environment variables: `$SHOP_URL`.

## Variables

1. Open the task, go to the **Settings** tab and find **Environment variables**.
2. Click **Add**, type the name on the left and the value on the right.
3. Click **Save changes**.

![The Environment variables of deploy-shop. SHOP_URL has the value https://shop.example.com and an open lock. DEPLOY_TOKEN shows only dots, a Replace button and a closed lock.](images/variables.webp)

Now use the name in the script:

```sh
curl --fail "$SHOP_URL/health"
```

You already have a `.env` file? Copy its content and paste it into an empty name field.
Every line becomes a variable.

In an [HTTP task](tasks.md#where-the-script-runs) there's no script. Write `${SHOP_URL}`,
with the braces, in the URL, a header or the body, and it's replaced with the value.

Everyone who can see the task can read its variables. For anything that shouldn't be read,
use a secret.

## Secrets

A secret is a variable with a closed lock, like `DEPLOY_TOKEN` in the picture. The script
uses it like any other, but from then on nobody can read it in Station, not even you. You
can only replace it or delete it. Station stores it encrypted.

Click the lock beside a variable to close it. If the name or value looks like a credential,
for example `DB_PASSWORD`, `API_TOKEN` or a URL with a password in it, the lock closes by
itself.

If the script prints the secret by accident, the log shows `[redacted]` in its place. That's
a safety net and has holes: a changed form of the value, such as `echo "$DEPLOY_TOKEN" |
base64`, is printed. Whoever may edit the script can get at the secret this way, so be
careful who gets [that permission](access.md#roles).

Two things to know if you run the station yourself. Secrets need daemon 1.14.0 or newer on
the server. And they're encrypted with a key made from the station's
`RUNWISP_AUTH_SECRET_KEY`, so if you ever [change that
key](backups.md#changing-the-auth-secret), you have to type in every secret again.

## Runner variables

`clear-cache` runs on web-01 and web-02, but each of them serves a different domain. Instead
of two scripts, keep one that says `$SITE_DOMAIN`, and set the value on each server:

1. Go to **Runners** and open web-01.
2. Under **Runner variables**, add `SITE_DOMAIN` with `shop.example.com`, and save.
3. Do the same on web-02 with `blog.example.com`.

These can be secrets too, with the same lock.

Every task on that runner now gets the value. If a task has a variable with the same name,
the task's own value is used.

A task from a [`runwisp.toml`](runwisp-toml.md) file gets runner variables only after you've
changed its script or its variables in Station.

## Inputs

`deploy-shop` on web-02 puts a new version of the shop online. Which version is different
every time, so Station should ask. For that, the task needs a parameter:

1. Open the task's **Definition** tab and click **Add parameter**.
2. Fill in **Name**, here `VERSION`, and a **Default**, here `main`. The description is
   shown to the person who starts the run.

   ![The Add parameter dialog with the name VERSION, passed as an environment variable, the default main and the description Git tag or branch to deploy.](images/add-parameter.webp)

3. Click **Add parameter**, then use `$VERSION` in the script and click **Save changes**:

   ```sh
   echo "Deploying $VERSION"
   cd /srv/shop
   git fetch origin "$VERSION"
   git checkout --detach FETCH_HEAD
   ```

**Run now** opens a dialog from now on:

![The dialog Run with parameters. It asks for VERSION, and 1.4.2 is typed in.](images/run-with-parameters.webp)

Type `1.4.2`, click **Run**, and the script gets that value for this one run. The run's
**Details** show later which version it was, and **Rerun** uses the same one again.

The other fields are there to prevent mistakes:

- **Required** means that the run can't start while the field is empty.
- **Choices, one per line** turns the text field into a list to pick from, such as `staging`
  and `production`. **Allow other values** still lets people type something else.
- With the **Type** set to **Number**, only a number is accepted.

When a schedule starts the task, nobody is there to answer, so it uses the defaults. A
required parameter without a default can't work on a schedule, and Station tells you so.

People who start runs need the permission to choose [input
values](access.md#roles-and-permissions). Without it they can only start the task with the
defaults. A script or a CI job can send the values [through the API](api.md#starting-a-run).

### Pass a value on the command line

Many scripts take their values on the command line instead of from the environment. Say you
have this one on the server:

```sh
/usr/local/bin/deploy.sh --env staging --dry-run 1.4.2
```

You could write the task like this, with three environment variables and an `if`:

```sh
if [ "$DRY_RUN" = "1" ]; then
  /usr/local/bin/deploy.sh --env "$TARGET" --dry-run "$VERSION"
else
  /usr/local/bin/deploy.sh --env "$TARGET" "$VERSION"
fi
```

It's shorter if Station adds the values to the command. Then the whole script is one line:

```sh
/usr/local/bin/deploy.sh
```

and the task has three parameters, in this order, each with another choice in **Pass as**:

| Name | Pass as | You enter | Added to the command |
| --- | --- | --- | --- |
| `--env` | Option | `staging` | `--env staging` |
| `--dry-run` | Flag | switched on | `--dry-run` |
| `version` | Argument | `1.4.2` | `1.4.2` |

What runs on the server is exactly the command from above. If the flag is off or an optional
field is empty, that part is left out. If a program wants `--env=staging` in one piece, name
the option `--env=`, with the equals sign.

The values always go to the end of the last command in the script. Put the command that
needs them last, or collect everything in a function and call that at the end:

```sh
main() {
  /usr/local/bin/deploy.sh "$@"
  /usr/local/bin/clear-cache.sh
}
main
```

Station adds the values after `main`, and `"$@"` passes them on to `deploy.sh`. The line
after it gets nothing extra.

This works for shell scripts without a container. Container and HTTP tasks can only take
environment variables, so **Pass as** isn't shown there.
