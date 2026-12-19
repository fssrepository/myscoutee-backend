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
    let labels = localization::controller::caches(db).await?;
    for registry in &registries {
        let stream = if registry.demo {
            &db.demo_changes
        } else {
            &db.changes
        };
        {
            let state = chat_state.clone();
            let redis = db.redis.clone();
            let login = login.clone();
            domain::payments::service::event_payment_cancellation::watch(
                stream,
                registry.clone(),
                login.clone(),
                move |demo, profile, id, uid| {
                    let state = state.clone();
                    let redis = redis.clone();
                    let login = login.clone();
                    async move {
                        domain::events::controller::activities_members::apply_event_removal(
                            &login.roles(demo).outbox,
                            &redis,
                            &state,
                            &profile,
                            &id,
                            &uid,
                        )
                        .await
                        .map(|_| ())
                        .map_err(|status| mongodb::error::Error::custom(status.to_string()))
                    }
                },
            );
        }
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
        domain::payments::service::event_checkout_basket_purge::watch(
            stream,
            registry.clone(),
            login.clone(),
        );
    }
    let routes = axum::Router::new()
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
