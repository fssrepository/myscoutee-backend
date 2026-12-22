use myscoutee_base::{
    common::bootstrap::{Databases, Error},
    domain::{accounts, chat, localization, notifications},
};
use product::common;
use product::domain;

pub const DEFAULT_APK: i32 = 1;

pub async fn register(db: &Databases) -> Result<super::Assembly, Error> {
    for database in std::iter::once(&db.real).chain((!db.shared).then_some(&db.demo)) {
        domain::payments::config::ensure_basket_indexes(database).await?;
    }
    let mut login = accounts::AccountLogin::start(db).await?;
    login.workspace = Some(domain::accounts::service::community_group_profiles::select);
    login.notifications = notifications::Routing {
        parameters: Some(common::config::platform_parameters::notifications),
        workspaces: Some(domain::groups::service::group_directory::notification_workspaces),
    };
    let login = std::sync::Arc::new(login);
    let chat_state =
        chat::controller::chats::ChatState::client(&login, domain::chat::config::presentation());
    let registries = notifications::service::scheduled_jobs(db, true);
    let labels = localization::transport::caches()?;
    let memberships = domain::events::transport::checkout_memberships::MEMBERSHIPS.client()?;
    for registry in &registries {
        let stream = if registry.demo {
            &db.demo_changes
        } else {
            &db.changes
        };
        let client = memberships.clone();
        domain::payments::service::event_payment_cancellation::watch_payments(
            stream,
            registry.clone(),
            login.clone(),
            move |job| {
                let client = client.clone();
                async move {
                    domain::events::transport::checkout_memberships::send(
                        &client,
                        job.registry.demo,
                        job.group.as_deref(),
                        None,
                    )
                    .await
                }
            },
        );
        domain::payments::service::exchange_rate_job::watch(
            stream,
            registry.clone(),
            login.clone(),
        );
        domain::payments::service::payment_method_expiry_task::watch(
            stream,
            registry.clone(),
            login.clone(),
        );
        domain::payments::service::event_checkout_basket_purge::watch_with(
            stream,
            registry.clone(),
            login.clone(),
            domain::payments::service::event_checkout_basket_purge::Memberships::Remote(
                memberships.clone(),
            ),
        );
    }
    let routes = domain::payments::transport::cancellations::routes(login.clone())?
        .merge(domain::payments::controller::admin_payment_simulator::routes(login.clone()))
        .merge(domain::payments::controller::saved_payment_methods::routes(
            login.clone(),
        ))
        .merge(
            domain::payments::controller::payment_gateway_webhook::routes(
                login.clone(),
                chat_state.clone(),
            ),
        )
        .merge(domain::payments::controller::payment_rest::routes(
            login.clone(),
            labels.clone(),
        ));
    Ok((
        routes.merge(product::domain::payments::transport::routes(db)?),
        None,
    ))
}
